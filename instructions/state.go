package instructions

import (
	"context"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	solRpc "github.com/gagliardetto/solana-go/rpc"
)

func getAccountData(ctx context.Context, address solana.PublicKey, client *solRpc.Client) ([]byte, error) {
	account, err := client.GetAccountInfoWithOpts(ctx, address, &solRpc.GetAccountInfoOpts{
		Commitment: client.DefaultCommitment(),
	})
	if err != nil {
		return nil, fmt.Errorf("get DBC account %s: %w", address, err)
	}
	if account == nil || account.Value == nil || account.Value.Data == nil {
		return nil, fmt.Errorf("missing DBC account data for %s", address)
	}
	if account.Value.Owner != dbc.ProgramID {
		return nil, fmt.Errorf("account %s has unexpected owner %s", address, account.Value.Owner)
	}
	return account.Value.Data.GetBinary(), nil
}

// GetPoolConfig fetches and decodes a DBC pool configuration.
func GetPoolConfig(ctx context.Context, configAddress solana.PublicKey, rpcClient *solRpc.Client) (*common.PoolConfig, error) {
	data, err := getAccountData(ctx, configAddress, rpcClient)
	if err != nil {
		return nil, err
	}
	return helpers.DeserializePoolConfig(data)
}

// GetPool fetches and decodes a DBC virtual pool.
func GetPool(ctx context.Context, poolAddress solana.PublicKey, rpcClient *solRpc.Client) (*common.Pool, error) {
	data, err := getAccountData(ctx, poolAddress, rpcClient)
	if err != nil {
		return nil, err
	}
	return helpers.DeserializePool(data)
}

// GetPoolFeeMetrics returns the pool's current unclaimed fees and cumulative trading fees.
func GetPoolFeeMetrics(ctx context.Context, poolAddress solana.PublicKey, rpcClient *solRpc.Client) (*common.PoolFeeMetrics, error) {
	pool, err := GetPool(ctx, poolAddress, rpcClient)
	if err != nil {
		return nil, fmt.Errorf("get pool fee metrics: %w", err)
	}
	metrics := &common.PoolFeeMetrics{}
	metrics.Current.PartnerBaseFee = pool.PartnerBaseFee
	metrics.Current.PartnerQuoteFee = pool.PartnerQuoteFee
	metrics.Current.CreatorBaseFee = pool.CreatorBaseFee
	metrics.Current.CreatorQuoteFee = pool.CreatorQuoteFee
	metrics.Total.TotalTradingBaseFee = pool.Metrics.TotalTradingBaseFee
	metrics.Total.TotalTradingQuoteFee = pool.Metrics.TotalTradingQuoteFee
	return metrics, nil
}

// GetPool reads a standard or transfer-hook pool at confirmed commitment.
func (c *DbcClient) GetPool(ctx context.Context, address solana.PublicKey) (*common.Pool, error) {
	return GetPool(ctx, address, c.rpc)
}

// GetPoolConfig returns the configuration shared by both DBC config variants.
func (c *DbcClient) GetPoolConfig(ctx context.Context, address solana.PublicKey) (*common.PoolConfig, error) {
	return GetPoolConfig(ctx, address, c.rpc)
}

// GetPoolFeeMetrics returns unclaimed partner and creator fees and lifetime
// trading fees in base units of the respective tokens.
func (c *DbcClient) GetPoolFeeMetrics(ctx context.Context, pool solana.PublicKey) (*common.PoolFeeMetrics, error) {
	return GetPoolFeeMetrics(ctx, pool, c.rpc)
}

// PoolAccount pairs a pool's on-chain address with its decoded state.
type PoolAccount struct {
	Address solana.PublicKey
	State   *common.Pool
}

// GetPoolsByConfig returns every standard and transfer-hook pool for config.
// It returns an empty slice when no pools match. The RPC must support getProgramAccounts.
func (c *DbcClient) GetPoolsByConfig(ctx context.Context, config solana.PublicKey) ([]PoolAccount, error) {
	return c.listPools(ctx, config, false)
}

// GetPoolsByCreator includes both standard and transfer-hook pools currently owned by creator.
func (c *DbcClient) GetPoolsByCreator(ctx context.Context, creator solana.PublicKey) ([]PoolAccount, error) {
	return c.listPools(ctx, creator, true)
}

func (c *DbcClient) listPools(ctx context.Context, key solana.PublicKey, byCreator bool) ([]PoolAccount, error) {
	// Both layouts start with the discriminator, volatility tracker, config and creator.
	offset := uint64(8 + 64)
	if byCreator {
		offset += 32
	}
	pools := make([]PoolAccount, 0)
	for _, tag := range [][]byte{dbc.VirtualPoolDiscriminator, dbc.TransferHookPoolDiscriminator} {
		accounts, err := c.rpc.GetProgramAccountsWithOpts(ctx, dbc.ProgramID, &solRpc.GetProgramAccountsOpts{
			Commitment: c.rpc.DefaultCommitment(),
			Filters: []solRpc.RPCFilter{
				{Memcmp: &solRpc.RPCFilterMemcmp{Offset: 0, Bytes: tag}},
				{Memcmp: &solRpc.RPCFilterMemcmp{Offset: offset, Bytes: key[:]}},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("list pools for %s: %w", key, err)
		}
		for _, entry := range accounts {
			if entry == nil || entry.Account == nil || entry.Account.Data == nil || entry.Account.Owner != dbc.ProgramID {
				return nil, fmt.Errorf("invalid pool account returned for %s", key)
			}
			state, err := helpers.DeserializePool(entry.Account.Data.GetBinary())
			if err != nil {
				return nil, fmt.Errorf("decode pool %s: %w", entry.Pubkey, err)
			}
			field := state.Config
			if byCreator {
				field = state.Creator
			}
			if field != key {
				return nil, fmt.Errorf("pool %s does not match requested filter", entry.Pubkey)
			}
			pools = append(pools, PoolAccount{Address: entry.Pubkey, State: state})
		}
	}
	return pools, nil
}

// GetBondingCurveProgress returns the fraction of the migration quote threshold
// reached by a pool, from 0 to 1. A zero threshold is an invalid configuration.
func (c *DbcClient) GetBondingCurveProgress(ctx context.Context, address solana.PublicKey) (float64, error) {
	pool, err := c.GetPool(ctx, address)
	if err != nil {
		return 0, err
	}
	cfg, err := c.GetPoolConfig(ctx, pool.Config)
	if err != nil {
		return 0, err
	}
	if cfg.MigrationQuoteThreshold == 0 {
		return 0, fmt.Errorf("config %s has zero migration quote threshold", pool.Config)
	}
	if pool.QuoteReserve >= cfg.MigrationQuoteThreshold {
		return 1, nil
	}
	return float64(pool.QuoteReserve) / float64(cfg.MigrationQuoteThreshold), nil
}
