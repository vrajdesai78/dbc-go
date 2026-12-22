package instructions

import (
	"context"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	budget "github.com/gagliardetto/solana-go/programs/compute-budget"
)

// DAMM v2 config addresses in MigrationFeeOption order, from the DBC TypeScript SDK.
var dammConfigs = [...]string{
	"7F6dnUcRuyM2TwR8myT1dYypFXpPSxqwKNSFNkxyNESd",
	"2nHK1kju6XjphBLbNxpM5XRGFj7p9U8vvNzyZiha1z6k",
	"Hv8Lmzmnju6m7kcokVKvwqz7QPmdX9XfKjJsXz8RXcjp",
	"2c4cYd4reUYVRAB9kUUkrq55VPyy2FNQ3FDL4o12JXmq",
	"AkmQWebAwFvWk55wBoCr5D62C6VVDTzi84NJuD9H7cFD",
	"DbCRBj8McvPYHJG1ukj8RE15h2dCNUdTAESG49XpQ44u",
	"A8gMrEPJkacWkcb3DGwtJwTe16HktSEfvwtuDh2MCtck",
}

// MigrateToDammV2Params requires two fresh position NFT mint signers and a payer.
type MigrateToDammV2Params struct {
	Pool, Payer, FirstPositionMint, SecondPositionMint solana.PublicKey
}

// MigrateToDammV2 builds the compute budget and migration instructions after curve completion.
func (c *DbcClient) MigrateToDammV2(ctx context.Context, p MigrateToDammV2Params) ([]solana.Instruction, error) {
	first, second := p.FirstPositionMint, p.SecondPositionMint
	if p.Payer.IsZero() || first.IsZero() || second.IsZero() || first == second || p.Payer == first || p.Payer == second {
		return nil, fmt.Errorf("migration requires a payer and two distinct position mints")
	}
	state, err := c.GetPool(ctx, p.Pool)
	if err != nil {
		return nil, err
	}
	cfg, err := c.GetPoolConfig(ctx, state.Config)
	if err != nil {
		return nil, err
	}
	if state.IsMigrated != 0 || state.QuoteReserve < cfg.MigrationQuoteThreshold {
		return nil, fmt.Errorf("pool must be complete and unmigrated")
	}
	if cfg.MigrationOption != migrateToDammV2 || int(cfg.MigrationFeeOption) >= len(dammConfigs) || cfg.TokenType > tokenProgram2022 || cfg.QuoteTokenFlag > tokenProgram2022 {
		return nil, fmt.Errorf("unsupported DAMM v2 configuration")
	}
	config := solana.MustPublicKeyFromBase58(dammConfigs[cfg.MigrationFeeOption])
	amm := solana.MustPublicKeyFromBase58(common.DammV2ProgramID)
	pool, err := helpers.FindDammV2PoolPDA(config, state.BaseMint, cfg.QuoteMint)
	if err != nil {
		return nil, err
	}
	metadata, _, err := solana.FindProgramAddress([][]byte{[]byte("damm_v2"), p.Pool[:]}, dbc.ProgramID)
	if err != nil {
		return nil, err
	}
	var authority, event, baseVault, quoteVault, position1, position2, nft1, nft2 solana.PublicKey
	for _, address := range []struct {
		out   *solana.PublicKey
		seeds [][]byte
	}{
		{&authority, [][]byte{[]byte("pool_authority")}},
		{&event, [][]byte{[]byte("__event_authority")}},
		{&baseVault, [][]byte{[]byte("token_vault"), state.BaseMint[:], pool[:]}},
		{&quoteVault, [][]byte{[]byte("token_vault"), cfg.QuoteMint[:], pool[:]}},
		{&position1, [][]byte{[]byte("position"), first[:]}},
		{&position2, [][]byte{[]byte("position"), second[:]}},
		{&nft1, [][]byte{[]byte("position_nft_account"), first[:]}},
		{&nft2, [][]byte{[]byte("position_nft_account"), second[:]}},
	} {
		*address.out, _, err = solana.FindProgramAddress(address.seeds, amm)
		if err != nil {
			return nil, err
		}
	}
	programs := [...]solana.PublicKey{solana.TokenProgramID, solana.Token2022ProgramID}
	ix := dbc.NewMigrationDammV2InstructionBuilder().
		SetVirtualPoolAccount(p.Pool).SetMigrationMetadataAccount(metadata).SetConfigAccount(state.Config).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).SetPoolAccount(pool).
		SetFirstPositionNftMintAccount(first).SetFirstPositionNftAccountAccount(nft1).SetFirstPositionAccount(position1).
		SetSecondPositionNftMintAccount(second).SetSecondPositionNftAccountAccount(nft2).SetSecondPositionAccount(position2).
		SetDammPoolAuthorityAccount(authority).SetAmmProgramAccount(amm).SetBaseMintAccount(state.BaseMint).SetQuoteMintAccount(cfg.QuoteMint).
		SetTokenAVaultAccount(baseVault).SetTokenBVaultAccount(quoteVault).SetBaseVaultAccount(state.BaseVault).SetQuoteVaultAccount(state.QuoteVault).
		SetPayerAccount(p.Payer).SetTokenBaseProgramAccount(programs[cfg.TokenType]).SetTokenQuoteProgramAccount(programs[cfg.QuoteTokenFlag]).
		SetToken2022ProgramAccount(solana.Token2022ProgramID).SetDammEventAuthorityAccount(event).SetSystemProgramAccount(solana.SystemProgramID)
	ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(config))
	migration, err := ix.ValidateAndBuild()
	if err != nil {
		return nil, err
	}
	return []solana.Instruction{budget.NewSetComputeUnitLimitInstruction(600_000).Build(), migration}, nil
}
