package instructions

import (
	"context"
	"fmt"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
)

// ClaimCreatorTradingFee builds an offline claim for two classic SPL mints.
func ClaimCreatorTradingFee(
	pool solana.PublicKey,
	tokenAAccount solana.PublicKey,
	tokenBAccount solana.PublicKey,
	baseVault solana.PublicKey,
	quoteVault solana.PublicKey,
	baseMint solana.PublicKey,
	quoteMint solana.PublicKey,
	creator solana.PublicKey,
	maxBaseAmount uint64,
	maxQuoteAmount uint64,
) solana.Instruction {
	a := claimAccounts{
		pool: pool, baseAccount: tokenAAccount, quoteAccount: tokenBAccount,
		baseVault: baseVault, quoteVault: quoteVault, baseMint: baseMint, quoteMint: quoteMint,
		baseProgram: solana.TokenProgramID, quoteProgram: solana.TokenProgramID,
	}
	return a.creatorClaim(creator, maxBaseAmount, maxQuoteAmount)
}

func (a claimAccounts) creatorClaim(creator solana.PublicKey, base, quote uint64) solana.Instruction {
	return dbc.NewClaimCreatorTradingFeeInstructionBuilder().
		SetMaxBaseAmount(base).SetMaxQuoteAmount(quote).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).SetPoolAccount(a.pool).
		SetTokenAAccountAccount(a.baseAccount).SetTokenBAccountAccount(a.quoteAccount).
		SetBaseVaultAccount(a.baseVault).SetQuoteVaultAccount(a.quoteVault).
		SetBaseMintAccount(a.baseMint).SetQuoteMintAccount(a.quoteMint).
		SetCreatorAccount(creator).
		SetTokenBaseProgramAccount(a.baseProgram).SetTokenQuoteProgramAccount(a.quoteProgram).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID).Build()
}

// TransferPoolCreatorParams identifies the current signer and the new creator.
type TransferPoolCreatorParams struct {
	Pool       solana.PublicKey
	Creator    solana.PublicKey
	NewCreator solana.PublicKey
}

// TransferPoolCreator transfers only the DBC role, including unclaimed creator
// fees. The current creator signs. Mint and metadata authorities stay unchanged.
func (c *DbcClient) TransferPoolCreator(ctx context.Context, p TransferPoolCreatorParams) (solana.Instruction, error) {
	if p.NewCreator.IsZero() || p.Creator.IsZero() || p.Creator == p.NewCreator {
		return nil, fmt.Errorf("provide distinct, nonzero current and new creators")
	}
	pool, err := c.GetPool(ctx, p.Pool)
	if err != nil {
		return nil, err
	}
	if pool.Creator != p.Creator {
		return nil, fmt.Errorf("signer is not the current pool creator")
	}
	// Rust permits transfers before migration or after pool creation.
	const (
		preBondingCurve = 0
		createdPool     = 3
	)
	if pool.MigrationProgress != preBondingCurve && pool.MigrationProgress != createdPool {
		return nil, fmt.Errorf("cannot transfer creator during migration")
	}
	metadata, _, err := dbc.FindMigrationMetadataPDA(p.Pool)
	if err != nil {
		return nil, fmt.Errorf("derive migration metadata: %w", err)
	}
	return TransferPoolCreator(p.Pool, pool.Config, p.Creator, p.NewCreator, metadata), nil
}

// TransferPoolCreator builds an offline role transfer with the DAMM v1 metadata PDA.
func TransferPoolCreator(
	virtualPool solana.PublicKey,
	config solana.PublicKey,
	creator solana.PublicKey,
	newCreator solana.PublicKey,
	migrationMetadata solana.PublicKey,
) solana.Instruction {
	ix := dbc.NewTransferPoolCreatorInstructionBuilder().
		SetVirtualPoolAccount(virtualPool).SetConfigAccount(config).
		SetCreatorAccount(creator).SetNewCreatorAccount(newCreator).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID)
	ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(migrationMetadata))
	return ix.Build()
}
