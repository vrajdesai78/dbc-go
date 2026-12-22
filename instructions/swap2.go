package instructions

import (
	"bytes"
	"context"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/token"
)

// Swap builds ordered setup, swap2 and cleanup instructions. Submit them
// together with Payer's signature. The client never signs or sends a trade.
func (c *DbcClient) Swap(ctx context.Context, p SwapParams) ([]solana.Instruction, error) {
	if p.Payer.IsZero() || p.Direction > Sell {
		return nil, fmt.Errorf("%w: a swap requires a payer and valid direction", ErrInvalidParams)
	}
	params, err := p.swap2Amounts()
	if err != nil {
		return nil, err
	}
	cfg, err := c.resolveSwapPool(ctx, &p)
	if err != nil {
		return nil, err
	}
	var baseProgram, quoteProgram solana.PublicKey
	if p.BundledInitialization {
		quote, err := c.resolveQuoteMint(ctx, p.QuoteMint)
		if err != nil {
			return nil, err
		}
		baseProgram, quoteProgram = solana.TokenProgramID, quote.program
		if cfg.TokenType == tokenProgram2022 {
			baseProgram = solana.Token2022ProgramID
		}
	} else {
		baseProgram, quoteProgram, err = p.mintPrograms(ctx, c.rpc)
		if err != nil {
			return nil, err
		}
	}

	return c.buildResolvedSwap(ctx, p, params, cfg, baseProgram, quoteProgram)
}

func (c *DbcClient) buildResolvedSwap(ctx context.Context, p SwapParams, params dbc.SwapParameters2, cfg *common.PoolConfig, baseProgram, quoteProgram solana.PublicKey) ([]solana.Instruction, error) {
	ixs, cleanup, err := c.prepareSwapAccounts(ctx, &p, baseProgram, quoteProgram)
	if err != nil {
		return nil, err
	}

	// Both instructions share the same ordered accounts, including the
	// read-only program ID placeholder for a missing referral.
	accounts := p.builder(baseProgram, quoteProgram).GetAccounts()
	if cfg.EnableFirstSwapWithMinFee != 0 || (cfg.PoolFees.BaseFee.BaseFeeMode == feeRateLimiter && p.Direction == Buy) {
		accounts = append(accounts, solana.Meta(solana.SysVarInstructionsPubkey))
	}
	swap, err := p.buildSwap2(params, accounts)
	if err != nil {
		return nil, err
	}
	ixs = append(ixs, swap)
	if cleanup != nil {
		ixs = append(ixs, cleanup)
	}
	return ixs, nil
}

func (p SwapParams) buildSwap2(params dbc.SwapParameters2, accounts solana.AccountMetaSlice) (solana.Instruction, error) {
	if len(p.ReferralHookAccounts) > 0 && (len(p.BaseHookAccounts) == 0 || p.ReferralTokenAccount.IsZero()) {
		return nil, fmt.Errorf("referral hook requires base hook and referral")
	}
	if len(p.BaseHookAccounts) > 0 {
		accounts, info, err := withHookAccounts(accounts, p.BaseHookAccounts, p.ReferralHookAccounts)
		if err != nil {
			return nil, err
		}
		ix := dbc.NewSwap2WithTransferHookInstructionBuilder().SetParams(params).SetTransferHookAccountsInfo(info)
		if err := ix.SetAccounts(accounts); err != nil {
			return nil, err
		}
		ix.GetBaseMintAccount().WRITE() // The final buy revokes the hook.
		return ix.ValidateAndBuild()
	}
	ix := dbc.NewSwap2InstructionBuilder().SetParams(params)
	if err := ix.SetAccounts(accounts); err != nil {
		return nil, err
	}
	return ix.ValidateAndBuild()
}

// resolveSwapPool fills the client's local copy of the request. For a bundled
// initialization the config exists, but the pool and its vaults do not.
func (c *DbcClient) resolveSwapPool(ctx context.Context, p *SwapParams) (*common.PoolConfig, error) {
	if p.BundledInitialization {
		if p.Config.IsZero() || p.BaseMint.IsZero() || p.Direction != Buy {
			return nil, fmt.Errorf("%w: bundled buy requires config and new base mint", ErrInvalidParams)
		}
	} else {
		if p.Pool.IsZero() {
			return nil, fmt.Errorf("%w: missing swap pool", ErrInvalidParams)
		}
		pool, err := c.GetPool(ctx, p.Pool)
		if err != nil {
			return nil, err
		}
		if (!p.Config.IsZero() && p.Config != pool.Config) || (!p.BaseMint.IsZero() && p.BaseMint != pool.BaseMint) {
			return nil, fmt.Errorf("%w: config or base mint does not match pool", ErrPoolConfigMismatch)
		}
		p.Config, p.BaseMint = pool.Config, pool.BaseMint
		p.BaseVault, p.QuoteVault = pool.BaseVault, pool.QuoteVault
	}
	data, err := getAccountData(ctx, p.Config, c.rpc)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data, dbc.ConfigWithTransferHookDiscriminator) != (len(p.BaseHookAccounts) > 0) {
		return nil, fmt.Errorf("supply base hook accounts only for transfer-hook pools")
	}
	cfg, err := helpers.DeserializePoolConfig(data)
	if err != nil {
		return nil, err
	}
	if !p.QuoteMint.IsZero() && p.QuoteMint != cfg.QuoteMint {
		return nil, fmt.Errorf("%w: quote mint does not match config", ErrPoolConfigMismatch)
	}
	p.QuoteMint = cfg.QuoteMint

	if p.BundledInitialization {
		if cfg.TokenType > tokenProgram2022 || cfg.PoolFees.BaseFee.BaseFeeMode == feeRateLimiter || cfg.MigrationOption == migrateToDammV1 || p.BaseMint == p.QuoteMint {
			return nil, fmt.Errorf("bundled buy requires a supported CreatePool config")
		}
		pool, err := helpers.FindDbcPoolPDA(p.QuoteMint, p.BaseMint, p.Config)
		if err != nil {
			return nil, err
		}
		if !p.Pool.IsZero() && pool != p.Pool {
			return nil, fmt.Errorf("%w: wrong bundled pool address", ErrPoolConfigMismatch)
		}
		p.Pool = pool
		p.BaseVault, _, err = dbc.FindBaseVaultPDA(p.BaseMint, pool)
		if err != nil {
			return nil, fmt.Errorf("derive base vault: %w", err)
		}
		p.QuoteVault, _, err = dbc.FindQuoteVaultPDA(p.QuoteMint, pool)
		if err != nil {
			return nil, fmt.Errorf("derive quote vault: %w", err)
		}
	}
	return cfg, nil
}

func (c *DbcClient) prepareSwapAccounts(ctx context.Context, p *SwapParams, baseProgram, quoteProgram solana.PublicKey) ([]solana.Instruction, solana.Instruction, error) {
	var err error
	quoteAccount, baseAccount := &p.InputTokenAccount, &p.OutputTokenAccount
	if p.Direction == Sell {
		quoteAccount, baseAccount = baseAccount, quoteAccount
	}
	var ixs []solana.Instruction
	if baseAccount.IsZero() {
		*baseAccount, _, err = solana.FindAssociatedTokenAddressWithProgram(p.Payer, p.BaseMint, baseProgram)
		if err != nil {
			return nil, nil, err
		}
		ixs = append(ixs, ata.NewCreateIdempotentInstructionWithTokenProgram(p.Payer, p.Payer, p.BaseMint, baseProgram).Build())
	}
	var cleanup solana.Instruction
	if quoteAccount.IsZero() && p.QuoteMint == solana.WrappedSol && !p.KeepWrappedSOL {
		funding := uint64(0)
		if p.Direction == Buy {
			funding = p.AmountIn
			if p.Mode == ExactOut {
				funding = p.MaxIn
			}
		}
		var setup []solana.Instruction
		*quoteAccount, setup, err = c.temporaryWSOL(ctx, p.Payer, p.Payer, "dbc-swap-wsol", funding)
		if err != nil {
			return nil, nil, err
		}
		ixs = append(ixs, setup...)
		cleanup = token.NewCloseAccountInstruction(*quoteAccount, p.Payer, p.Payer, nil).Build()
	} else if quoteAccount.IsZero() {
		*quoteAccount, _, err = solana.FindAssociatedTokenAddressWithProgram(p.Payer, p.QuoteMint, quoteProgram)
		if err != nil {
			return nil, nil, err
		}
		ixs = append(ixs, ata.NewCreateIdempotentInstructionWithTokenProgram(p.Payer, p.Payer, p.QuoteMint, quoteProgram).Build())
	}

	return ixs, cleanup, nil
}

func (p SwapParams) swap2Amounts() (dbc.SwapParameters2, error) {
	params := dbc.SwapParameters2{SwapMode: uint8(p.Mode)}
	switch p.Mode {
	case ExactIn, PartialFill:
		if p.AmountIn == 0 || p.AmountOut != 0 || p.MaxIn != 0 {
			return params, fmt.Errorf("%w: exact-in and partial-fill require positive AmountIn and only allow MinOut as the limit", ErrInvalidParams)
		}
		params.Amount0, params.Amount1 = p.AmountIn, p.MinOut
	case ExactOut:
		if p.AmountOut == 0 || p.MaxIn == 0 || p.AmountIn != 0 || p.MinOut != 0 {
			return params, fmt.Errorf("%w: exact-out requires AmountOut and MaxIn only", ErrInvalidParams)
		}
		params.Amount0, params.Amount1 = p.AmountOut, p.MaxIn
	default:
		return params, fmt.Errorf("%w: swap mode %d", ErrUnsupported, p.Mode)
	}
	return params, nil
}

func withHookAccounts(accounts solana.AccountMetaSlice, groups ...solana.AccountMetaSlice) (solana.AccountMetaSlice, dbc.TransferHookAccountsInfo, error) {
	var info dbc.TransferHookAccountsInfo
	for i, group := range groups {
		if len(group) == 0 {
			continue
		}
		if len(group) > 255 {
			return nil, info, fmt.Errorf("too many hook accounts")
		}
		for _, meta := range group {
			if meta == nil {
				return nil, info, fmt.Errorf("nil hook account")
			}
		}
		info.Slices = append(info.Slices, dbc.RemainingAccountsSlice{AccountsType: dbc.AccountsType(i), Length: uint8(len(group))})
		accounts = append(accounts, group...)
	}
	return accounts, info, nil
}
