package instructions

import (
	"context"
	"fmt"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
)

// WithdrawalRole selects which share to withdraw when one wallet holds both roles.
type WithdrawalRole uint8

const (
	// PartnerShare belongs to the config fee claimer.
	PartnerShare WithdrawalRole = iota
	// CreatorShare belongs to the current pool creator.
	CreatorShare
)

// WithdrawalParams pays quote tokens to the signer's associated token account, including WSOL.
type WithdrawalParams struct {
	Pool, Signer solana.PublicKey
	Role         WithdrawalRole
}

// WithdrawMigrationFee builds the one-time migration fee payout after curve completion.
func (c *DbcClient) WithdrawMigrationFee(ctx context.Context, p WithdrawalParams) ([]solana.Instruction, error) {
	return c.withdraw(ctx, p, false)
}

// WithdrawSurplus builds the one-time payout of the signer's share above the migration threshold.
func (c *DbcClient) WithdrawSurplus(ctx context.Context, p WithdrawalParams) ([]solana.Instruction, error) {
	return c.withdraw(ctx, p, true)
}

func (c *DbcClient) withdraw(ctx context.Context, p WithdrawalParams, surplus bool) ([]solana.Instruction, error) {
	if p.Role > CreatorShare || p.Signer.IsZero() {
		return nil, fmt.Errorf("invalid withdrawal role or signer")
	}
	pool, err := c.GetPool(ctx, p.Pool)
	if err != nil {
		return nil, err
	}
	cfg, err := c.GetPoolConfig(ctx, pool.Config)
	if err != nil {
		return nil, err
	}
	if pool.QuoteReserve < cfg.MigrationQuoteThreshold {
		return nil, fmt.Errorf("curve is incomplete")
	}
	if (p.Role == PartnerShare && p.Signer != cfg.FeeClaimer) || (p.Role == CreatorShare && p.Signer != pool.Creator) {
		return nil, fmt.Errorf("withdrawal signer does not match role")
	}
	program := solana.TokenProgramID
	if cfg.QuoteTokenFlag == tokenProgram2022 {
		program = solana.Token2022ProgramID
	}
	dest, _, err := solana.FindAssociatedTokenAddressWithProgram(p.Signer, cfg.QuoteMint, program)
	if err != nil {
		return nil, err
	}
	setup := ata.NewCreateIdempotentInstructionWithTokenProgram(p.Signer, p.Signer, cfg.QuoteMint, program).Build()
	fee := dbc.NewWithdrawMigrationFeeInstructionBuilder().SetFlag(uint8(p.Role)).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).SetConfigAccount(pool.Config).
		SetVirtualPoolAccount(p.Pool).SetTokenQuoteAccountAccount(dest).SetQuoteVaultAccount(pool.QuoteVault).
		SetQuoteMintAccount(cfg.QuoteMint).SetSenderAccount(p.Signer).SetTokenQuoteProgramAccount(program).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID)
	// All three IDL instructions use the same accounts in the same order.
	var builder interface {
		SetAccounts([]*solana.AccountMeta) error
		ValidateAndBuild() (*dbc.Instruction, error)
	} = fee
	if surplus {
		if p.Role == PartnerShare {
			builder = dbc.NewPartnerWithdrawSurplusInstructionBuilder()
		} else {
			builder = dbc.NewCreatorWithdrawSurplusInstructionBuilder()
		}
		if err := builder.SetAccounts(fee.GetAccounts()); err != nil {
			return nil, err
		}
	}
	ix, err := builder.ValidateAndBuild()
	if err != nil {
		return nil, err
	}
	return []solana.Instruction{setup, ix}, nil
}
