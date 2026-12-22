package instructions

import (
	"bytes"
	"context"
	"fmt"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/token"
)

// ClaimTradingFeeParams sets independent caps in token base units. Zero skips
// that token and math.MaxUint64 claims its full available balance. Payer and
// Receiver default to Claimer. Both Payer and Claimer must sign.
// Native SOL payouts include the temporary account's rent funded by Payer.
// Set KeepWrappedSOL to receive WSOL in the receiver's associated account.
type ClaimTradingFeeParams struct {
	Pool, Claimer                 solana.PublicKey
	Payer, Receiver               solana.PublicKey
	MaxBaseAmount, MaxQuoteAmount uint64
	KeepWrappedSOL                bool
	// BaseHookAccounts supplies the ordered extra accounts for a hook pool payout.
	BaseHookAccounts solana.AccountMetaSlice
}

type claimAccounts struct {
	config, pool              solana.PublicKey
	baseAccount, quoteAccount solana.PublicKey
	baseMint, quoteMint       solana.PublicKey
	baseVault, quoteVault     solana.PublicKey
	baseProgram, quoteProgram solana.PublicKey
}

type claimRole uint8

const (
	creatorRole claimRole = iota
	partnerRole
)

// ClaimCreatorTradingFee builds setup, claim and cleanup instructions for the pool creator.
func (c *DbcClient) ClaimCreatorTradingFee(ctx context.Context, p ClaimTradingFeeParams) ([]solana.Instruction, error) {
	return c.claimTradingFee(ctx, p, creatorRole)
}

// ClaimPartnerTradingFee builds setup, claim and cleanup instructions for the config's fee claimer.
func (c *DbcClient) ClaimPartnerTradingFee(ctx context.Context, p ClaimTradingFeeParams) ([]solana.Instruction, error) {
	return c.claimTradingFee(ctx, p, partnerRole)
}

func (c *DbcClient) claimTradingFee(ctx context.Context, p ClaimTradingFeeParams, role claimRole) ([]solana.Instruction, error) {
	if p.Claimer.IsZero() {
		return nil, fmt.Errorf("fee claimer is required")
	}
	if p.Payer.IsZero() {
		p.Payer = p.Claimer
	}
	if p.Receiver.IsZero() {
		p.Receiver = p.Claimer
	}

	data, err := getAccountData(ctx, p.Pool, c.rpc)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data, dbc.TransferHookPoolDiscriminator) != (len(p.BaseHookAccounts) > 0) {
		return nil, fmt.Errorf("supply base hook accounts only for transfer-hook pools")
	}
	pool, err := helpers.DeserializePool(data)
	if err != nil {
		return nil, err
	}
	if role == creatorRole && pool.Creator != p.Claimer {
		return nil, fmt.Errorf("signer is not the current pool creator")
	}
	cfg, err := c.GetPoolConfig(ctx, pool.Config)
	if err != nil {
		return nil, err
	}
	if role == partnerRole && cfg.FeeClaimer != p.Claimer {
		return nil, fmt.Errorf("signer is not the config fee claimer")
	}

	// The program records the two mint programs independently at config creation.
	programs := [...]solana.PublicKey{solana.TokenProgramID, solana.Token2022ProgramID}
	if cfg.TokenType > tokenProgram2022 || cfg.QuoteTokenFlag > tokenProgram2022 {
		return nil, fmt.Errorf("unsupported token program flags")
	}
	a := claimAccounts{
		config: pool.Config, pool: p.Pool, baseMint: pool.BaseMint, quoteMint: cfg.QuoteMint,
		baseVault: pool.BaseVault, quoteVault: pool.QuoteVault,
		baseProgram: programs[cfg.TokenType], quoteProgram: programs[cfg.QuoteTokenFlag],
	}
	a.baseAccount, _, err = solana.FindAssociatedTokenAddressWithProgram(p.Receiver, a.baseMint, a.baseProgram)
	if err != nil {
		return nil, fmt.Errorf("derive base fee account: %w", err)
	}
	base := ata.NewCreateIdempotentInstructionWithTokenProgram(p.Payer, p.Receiver, a.baseMint, a.baseProgram).Build()
	ixs := []solana.Instruction{base}
	var closeAccount solana.Instruction
	if cfg.QuoteMint == solana.WrappedSol && !p.KeepWrappedSOL && p.MaxQuoteAmount != 0 {
		var setup []solana.Instruction
		a.quoteAccount, setup, err = c.temporaryWSOL(ctx, p.Claimer, p.Payer, "dbc-claim-wsol", 0)
		if err != nil {
			return nil, err
		}
		ixs = append(ixs, setup...)
		closeAccount = token.NewCloseAccountInstruction(a.quoteAccount, p.Receiver, p.Claimer, nil).Build()
	} else {
		a.quoteAccount, _, err = solana.FindAssociatedTokenAddressWithProgram(p.Receiver, a.quoteMint, a.quoteProgram)
		if err != nil {
			return nil, fmt.Errorf("derive quote fee account: %w", err)
		}
		quote := ata.NewCreateIdempotentInstructionWithTokenProgram(p.Payer, p.Receiver, a.quoteMint, a.quoteProgram).Build()
		ixs = append(ixs, quote)
	}
	var claim solana.Instruction
	if role == creatorRole {
		claim = a.creatorClaim(p.Claimer, p.MaxBaseAmount, p.MaxQuoteAmount)
	} else {
		claim = a.partnerClaim(p.Claimer, p.MaxBaseAmount, p.MaxQuoteAmount)
	}
	if len(p.BaseHookAccounts) > 0 {
		accounts, info, err := withHookAccounts(claim.Accounts(), p.BaseHookAccounts)
		if err != nil {
			return nil, err
		}
		if role == creatorRole {
			ix := dbc.NewClaimCreatorTradingFee2InstructionBuilder().SetMaxBaseAmount(p.MaxBaseAmount).SetMaxQuoteAmount(p.MaxQuoteAmount).SetTransferHookAccountsInfo(info)
			if err := ix.SetAccounts(accounts); err != nil {
				return nil, err
			}
			claim, err = ix.ValidateAndBuild()
		} else {
			ix := dbc.NewClaimTradingFee2InstructionBuilder().SetMaxAmountA(p.MaxBaseAmount).SetMaxAmountB(p.MaxQuoteAmount).SetTransferHookAccountsInfo(info)
			if err := ix.SetAccounts(accounts); err != nil {
				return nil, err
			}
			claim, err = ix.ValidateAndBuild()
		}
		if err != nil {
			return nil, err
		}
	}
	ixs = append(ixs, claim)
	if closeAccount != nil {
		ixs = append(ixs, closeAccount)
	}
	return ixs, nil
}
