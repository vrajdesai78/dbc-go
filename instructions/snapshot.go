package instructions

import (
	"context"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	token2022 "github.com/gagliardetto/solana-go/programs/token-2022"
	"github.com/gagliardetto/solana-go/rpc"
	"github.com/gagliardetto/solana-go/sysvar"
)

// SwapSnapshot binds an existing pool, its config, mint owners and epoch fees
// to one confirmed RPC response. Obtain it with GetSwapSnapshot.
type SwapSnapshot struct {
	address                         solana.PublicKey
	pool                            *common.Pool
	config                          *common.PoolConfig
	slot                            uint64
	clock                           sysvar.Clock
	baseProgram, quoteProgram, hook solana.PublicKey
	quoteFee                        *TransferFee
}

// Slot returns the observation slot of the final getMultipleAccounts response.
func (s *SwapSnapshot) Slot() uint64 { return s.slot }

// GetSwapSnapshot discovers account addresses, then rereads all quote inputs
// together. Refresh before trading when the pool, fee period or epoch changes.
func (c *DbcClient) GetSwapSnapshot(ctx context.Context, address solana.PublicKey) (*SwapSnapshot, error) {
	pool, err := c.GetPool(ctx, address)
	if err != nil {
		return nil, err
	}
	config, err := c.GetPoolConfig(ctx, pool.Config)
	if err != nil {
		return nil, err
	}
	keys := []solana.PublicKey{address, pool.Config, pool.BaseMint, config.QuoteMint, solana.SysVarClockPubkey}
	result, err := c.rpc.GetMultipleAccountsWithOpts(ctx, keys, &rpc.GetMultipleAccountsOpts{Commitment: c.rpc.DefaultCommitment(), Encoding: solana.EncodingBase64})
	if err != nil {
		return nil, fmt.Errorf("read swap snapshot for %s: %w", address, err)
	}
	if result == nil || len(result.Value) != len(keys) {
		return nil, fmt.Errorf("incomplete swap snapshot for %s", address)
	}
	for i, a := range result.Value {
		if a == nil || a.Data == nil {
			return nil, fmt.Errorf("missing snapshot account %s", keys[i])
		}
	}
	a := result.Value
	if a[0].Owner != dbc.ProgramID || a[1].Owner != dbc.ProgramID {
		return nil, fmt.Errorf("%w: unexpected account owner for pool %s or config %s", ErrPoolConfigMismatch, address, pool.Config)
	}
	s := &SwapSnapshot{address: address, slot: result.Context.Slot}
	s.pool, err = helpers.DeserializePool(a[0].Data.GetBinary())
	if err != nil {
		return nil, fmt.Errorf("decode pool %s: %w", address, err)
	}
	s.config, s.hook, err = helpers.DecodeConfig(a[1].Data.GetBinary())
	if err != nil {
		return nil, fmt.Errorf("decode config %s: %w", pool.Config, err)
	}
	expected, err := helpers.FindDbcPoolPDA(config.QuoteMint, pool.BaseMint, pool.Config)
	if err != nil {
		return nil, err
	}
	if expected != address || s.pool.Config != pool.Config || s.pool.BaseMint != pool.BaseMint || s.config.QuoteMint != config.QuoteMint {
		return nil, fmt.Errorf("%w: pool %s config %s", ErrPoolConfigMismatch, address, pool.Config)
	}
	clock, err := sysvar.DecodeClock(a[4].Data.GetBinary())
	if err != nil {
		return nil, fmt.Errorf("decode clock: %w", err)
	}
	if clock.UnixTimestamp < 0 {
		return nil, fmt.Errorf("%w: negative chain time", ErrInvalidParams)
	}
	s.clock = *clock
	s.baseProgram, err = mintProgram(pool.BaseMint, a[2])
	if err != nil {
		return nil, err
	}
	s.quoteProgram, err = mintProgram(config.QuoteMint, a[3])
	if err != nil {
		return nil, err
	}
	if (s.baseProgram == solana.Token2022ProgramID) != (s.config.TokenType == tokenProgram2022) || (s.quoteProgram == solana.Token2022ProgramID) != (s.config.QuoteTokenFlag == tokenProgram2022) {
		return nil, fmt.Errorf("%w: mint owners disagree with config %s", ErrPoolConfigMismatch, pool.Config)
	}
	if s.baseProgram == solana.Token2022ProgramID {
		fee, err := mintTransferFee(a[2], clock.Epoch, s.hook)
		if err != nil {
			return nil, fmt.Errorf("base mint %s: %w", pool.BaseMint, err)
		}
		if s.pool.IsMigrated == 0 {
			want := TransferFee{}
			if s.config.TransferFeeFlag == 1 {
				want = TransferFee{BasisPoints: s.config.TransferFeeBasisPoints, MaximumFee: ^uint64(0)}
			}
			if fee != want {
				return nil, fmt.Errorf("%w: base transfer fee differs from config %s", ErrPoolConfigMismatch, pool.Config)
			}
		}
	}
	if s.quoteProgram == solana.Token2022ProgramID {
		fee, err := mintTransferFee(a[3], clock.Epoch, solana.PublicKey{})
		if err != nil {
			return nil, fmt.Errorf("quote mint %s: %w", config.QuoteMint, err)
		}
		s.quoteFee = &fee
	}
	return s, nil
}

func mintTransferFee(account *rpc.Account, epoch uint64, hook solana.PublicKey) (TransferFee, error) {
	mint, err := token2022.DecodeMintWithExtensions(account.Data.GetBinary())
	if err != nil {
		return TransferFee{}, err
	}
	var program solana.PublicKey
	if mint.TransferHook != nil {
		program = mint.TransferHook.ProgramID.Key
	}
	if len(mint.Unknown) > 0 || mint.NonTransferable || program != hook {
		return TransferFee{}, fmt.Errorf("%w: incompatible mint extensions", ErrUnsupported)
	}
	fees := mint.TransferFeeConfig
	if fees == nil {
		return TransferFee{}, nil
	}
	fee := fees.OlderTransferFee
	if epoch >= fees.NewerTransferFee.Epoch {
		fee = fees.NewerTransferFee
	}
	return TransferFee{BasisPoints: fee.TransferFeeBasisPoints, MaximumFee: fee.MaximumFee}, nil
}

// QuoteRequest specifies wallet units (output for ExactOut, input otherwise)
// and slippage in basis points for a previously observed pool.
type QuoteRequest struct {
	Direction   TradeDirection
	Mode        SwapMode
	Amount      uint64
	SlippageBps uint16
	HasReferral bool
}

// Quote computes a trade offline using the snapshot's original state and clock.
func (s *SwapSnapshot) Quote(p QuoteRequest) (SwapQuoteResult, error) {
	if s == nil || s.pool == nil {
		return SwapQuoteResult{}, ErrInvalidParams
	}
	params := SwapQuoteParams{
		Pool: s.pool, Config: s.config, QuoteTransferFee: s.quoteFee,
		CurrentSlot: s.clock.Slot, CurrentTimestamp: uint64(s.clock.UnixTimestamp),
		Direction: p.Direction, Mode: p.Mode, Amount: p.Amount, SlippageBps: p.SlippageBps, HasReferral: p.HasReferral}
	q, err := params.quote()
	if err != nil {
		return SwapQuoteResult{}, fmt.Errorf("quote pool %s at slot %d: %w", s.address, s.slot, err)
	}
	return q, nil
}

// SwapFromSnapshot builds swap2 without rereading the pool, config or mints.
// Temporary SOL wrapping may still require a rent lookup. Supply the same
// direction, mode, referral and slippage limits used for the quote.
func (c *DbcClient) SwapFromSnapshot(ctx context.Context, s *SwapSnapshot, p SwapParams) ([]solana.Instruction, error) {
	if s == nil || s.pool == nil || p.BundledInitialization || p.Payer.IsZero() || p.Direction > Sell {
		return nil, ErrInvalidParams
	}
	if (!p.Pool.IsZero() && p.Pool != s.address) || (!p.Config.IsZero() && p.Config != s.pool.Config) ||
		(!p.BaseMint.IsZero() && p.BaseMint != s.pool.BaseMint) || (!p.QuoteMint.IsZero() && p.QuoteMint != s.config.QuoteMint) {
		return nil, fmt.Errorf("%w: snapshot for pool %s", ErrPoolConfigMismatch, s.address)
	}
	if s.hook.IsZero() != (len(p.BaseHookAccounts) == 0) {
		return nil, fmt.Errorf("%w: hook accounts disagree with pool", ErrInvalidParams)
	}
	params, err := p.swap2Amounts()
	if err != nil {
		return nil, err
	}
	p.Pool, p.Config, p.BaseMint, p.QuoteMint = s.address, s.pool.Config, s.pool.BaseMint, s.config.QuoteMint
	p.BaseVault, p.QuoteVault = s.pool.BaseVault, s.pool.QuoteVault
	return c.buildResolvedSwap(ctx, p, params, s.config, s.baseProgram, s.quoteProgram)
}
