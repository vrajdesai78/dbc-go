package instructions

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
)

// CreatePoolParams describes a new SPL Token or Token-2022 pool under an existing DBC config.
// BaseMint must be a fresh signer. PoolCreator and Payer can be the same signer.
type CreatePoolParams struct {
	Config      solana.PublicKey
	PoolCreator solana.PublicKey
	Payer       solana.PublicKey
	BaseMint    solana.PublicKey
	Name        string
	Symbol      string
	URI         string
}

// CreatePool builds the initialization instruction selected by the config. DBC creates the
// mint, vaults and metadata, charging rent and any configured fee to Payer.
// The caller signs with BaseMint, PoolCreator and Payer.
func (c *DbcClient) CreatePool(ctx context.Context, p CreatePoolParams) ([]solana.Instruction, error) {
	if p.Config.IsZero() || p.BaseMint.IsZero() || p.PoolCreator.IsZero() || p.Payer.IsZero() {
		return nil, fmt.Errorf("config, base mint, pool creator and payer are required")
	}
	if p.BaseMint == p.Config || p.BaseMint == p.Payer || p.BaseMint == p.PoolCreator {
		return nil, fmt.Errorf("base mint must be a fresh signer")
	}
	if !utf8.ValidString(p.Name) || !utf8.ValidString(p.Symbol) || !utf8.ValidString(p.URI) {
		return nil, fmt.Errorf("token metadata must be valid UTF-8")
	}
	if len(p.Name) > 32 || len(p.Symbol) > 10 || len(p.URI) > 200 {
		return nil, fmt.Errorf("metadata exceeds Metaplex limits of 32 name, 10 symbol or 200 URI bytes")
	}
	data, err := getAccountData(ctx, p.Config, c.rpc)
	if err != nil {
		return nil, err
	}
	cfg, hook, err := helpers.DecodeConfig(data)
	if err != nil {
		return nil, fmt.Errorf("read pool config: %w", err)
	}
	if cfg.TokenType > tokenProgram2022 {
		return nil, fmt.Errorf("unknown base token program")
	}
	if cfg.PoolFees.BaseFee.BaseFeeMode == feeRateLimiter || cfg.MigrationOption == migrateToDammV1 {
		return nil, fmt.Errorf("new pools cannot use a rate limiter or DAMM v1 migration")
	}
	if p.BaseMint == cfg.QuoteMint {
		return nil, fmt.Errorf("base and quote mints must differ")
	}
	quote, err := c.resolveQuoteMint(ctx, cfg.QuoteMint)
	if err != nil {
		return nil, err
	}
	pool, err := helpers.FindDbcPoolPDA(cfg.QuoteMint, p.BaseMint, p.Config)
	if err != nil {
		return nil, fmt.Errorf("derive pool: %w", err)
	}
	baseVault, _, err := dbc.FindBaseVaultPDA(p.BaseMint, pool)
	if err != nil {
		return nil, fmt.Errorf("derive base vault: %w", err)
	}
	quoteVault, _, err := dbc.FindQuoteVaultPDA(cfg.QuoteMint, pool)
	if err != nil {
		return nil, fmt.Errorf("derive quote vault: %w", err)
	}
	if cfg.TokenType == tokenProgram2022 {
		ix := dbc.NewInitializeVirtualPoolWithToken2022InstructionBuilder().
			SetParams(dbc.InitializePoolParameters{Name: p.Name, Symbol: p.Symbol, Uri: p.URI}).
			SetConfigAccount(p.Config).SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).
			SetCreatorAccount(p.PoolCreator).SetBaseMintAccount(p.BaseMint).SetQuoteMintAccount(cfg.QuoteMint).
			SetPoolAccount(pool).SetBaseVaultAccount(baseVault).SetQuoteVaultAccount(quoteVault).
			SetPayerAccount(p.Payer).SetTokenQuoteProgramAccount(quote.program).
			SetTokenProgramAccount(solana.Token2022ProgramID).SetSystemProgramAccount(solana.SystemProgramID).
			SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID)
		if !quote.badge.IsZero() {
			ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(quote.badge))
		}
		if !hook.IsZero() {
			h := dbc.NewInitializeVirtualPoolWithToken2022TransferHookInstructionBuilder().SetParams(ix.Params)
			// The hook program follows the two vaults in the hook variant.
			accounts := slices.Insert(ix.GetAccounts(), 8, solana.Meta(hook))
			if err := h.SetAccounts(accounts); err != nil {
				return nil, err
			}
			built, err := h.ValidateAndBuild()
			if err != nil {
				return nil, err
			}
			return []solana.Instruction{built}, nil
		}
		built, err := ix.ValidateAndBuild()
		if err != nil {
			return nil, err
		}
		return []solana.Instruction{built}, nil
	}
	metadata, _, err := solana.FindTokenMetadataAddress(p.BaseMint)
	if err != nil {
		return nil, fmt.Errorf("derive mint metadata: %w", err)
	}

	ix := p.poolBuilder(cfg.QuoteMint, pool, baseVault, quoteVault, metadata, quote.program)
	if !quote.badge.IsZero() {
		ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(quote.badge))
	}
	instruction, err := ix.ValidateAndBuild()
	if err != nil {
		return nil, fmt.Errorf("build SPL pool: %w", err)
	}
	return []solana.Instruction{instruction}, nil
}

func (p CreatePoolParams) poolBuilder(quoteMint, pool, baseVault, quoteVault, metadata, quoteProgram solana.PublicKey) *dbc.InitializeVirtualPoolWithSplToken {
	return dbc.NewInitializeVirtualPoolWithSplTokenInstructionBuilder().
		SetParams(dbc.InitializePoolParameters{Name: p.Name, Symbol: p.Symbol, Uri: p.URI}).
		SetConfigAccount(p.Config).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).
		SetCreatorAccount(p.PoolCreator).
		SetBaseMintAccount(p.BaseMint).
		SetQuoteMintAccount(quoteMint).
		SetPoolAccount(pool).
		SetBaseVaultAccount(baseVault).
		SetQuoteVaultAccount(quoteVault).
		SetMintMetadataAccount(metadata).
		SetMetadataProgramAccount(solana.TokenMetadataProgramID).
		SetPayerAccount(p.Payer).
		SetTokenQuoteProgramAccount(quoteProgram).
		SetTokenProgramAccount(solana.TokenProgramID).
		SetSystemProgramAccount(solana.SystemProgramID).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).
		SetProgramAccount(dbc.ProgramID)
}

// InitializeVirtualPoolWithSplToken builds an offline instruction for classic
// SPL base and quote mints. Use CreatePool to resolve accounts from a config.
func InitializeVirtualPoolWithSplToken(
	config solana.PublicKey,
	poolCreator solana.PublicKey,
	baseMint solana.PublicKey,
	quoteMint solana.PublicKey,
	pool solana.PublicKey,
	baseVault solana.PublicKey,
	quoteVault solana.PublicKey,
	mintMetadata solana.PublicKey,
	payer solana.PublicKey,
	name string,
	symbol string,
	uri string,
) solana.Instruction {
	p := CreatePoolParams{Config: config, PoolCreator: poolCreator, BaseMint: baseMint, Payer: payer, Name: name, Symbol: symbol, URI: uri}
	return p.poolBuilder(quoteMint, pool, baseVault, quoteVault, mintMetadata, solana.TokenProgramID).Build()
}
