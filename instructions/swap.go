package instructions

import (
	"context"
	"fmt"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
)

// SwapParams uses token base units. For client.Swap, supply Pool, Payer (the
// trader), Direction, Mode, and the matching amounts. ExactIn and PartialFill
// use AmountIn and MinOut. ExactOut uses AmountOut and MaxIn.
// Leave ReferralTokenAccount zero for no referral. Explicit input or output
// accounts must already exist and bypass automatic setup for that side.
// The legacy SwapWithRPC requires all account fields and uses AmountIn and MinOut.
type SwapParams struct {
	Config, Pool                          solana.PublicKey
	InputTokenAccount, OutputTokenAccount solana.PublicKey
	BaseVault, QuoteVault                 solana.PublicKey
	BaseMint, QuoteMint                   solana.PublicKey
	Payer                                 solana.PublicKey
	ReferralTokenAccount                  solana.PublicKey
	AmountIn, MinOut                      uint64
	AmountOut, MaxIn                      uint64
	Direction                             TradeDirection
	Mode                                  SwapMode
	// Use the payer's WSOL ATA instead of wrapping or unwrapping native SOL.
	KeepWrappedSOL bool
	// For a swap after CreatePool in the same transaction, provide Config
	// and BaseMint. The new pool and mint are not yet available via RPC.
	BundledInitialization bool
	// Ordered extra metas for the base transfer and optional base referral transfer.
	// Each group includes the hook program and its validation account.
	BaseHookAccounts, ReferralHookAccounts solana.AccountMetaSlice
}

// Swap builds an offline swap for two classic SPL mints. Pass solana.PublicKey{}
// for no referral. For existing mints of either token program, use SwapWithRPC.
func Swap(
	config solana.PublicKey,
	pool solana.PublicKey,
	userInputTokenAccount solana.PublicKey,
	userOutputTokenAccount solana.PublicKey,
	baseVault solana.PublicKey,
	quoteVault solana.PublicKey,
	baseMint solana.PublicKey,
	quoteMint solana.PublicKey,
	payer solana.PublicKey,
	referralTokenAccount solana.PublicKey,
	amountIn uint64,
	minOut uint64,
) solana.Instruction {
	p := SwapParams{
		Config: config, Pool: pool,
		InputTokenAccount: userInputTokenAccount, OutputTokenAccount: userOutputTokenAccount,
		BaseVault: baseVault, QuoteVault: quoteVault,
		BaseMint: baseMint, QuoteMint: quoteMint,
		Payer: payer, ReferralTokenAccount: referralTokenAccount,
		AmountIn: amountIn, MinOut: minOut,
	}
	ix := p.legacyBuilder(solana.TokenProgramID, solana.TokenProgramID)
	// Preserve the original builder's writable payer flag.
	ix.GetPayerAccount().WRITE()
	return ix.Build()
}

// SwapWithRPC resolves both existing mint owners in one RPC read and builds
// a swap instruction. The caller supplies token accounts for those programs.
func SwapWithRPC(ctx context.Context, client *rpc.Client, p SwapParams) (solana.Instruction, error) {
	if client == nil {
		return nil, fmt.Errorf("swap requires an RPC client")
	}
	base, quote, err := p.mintPrograms(ctx, client)
	if err != nil {
		return nil, err
	}
	return p.legacyBuilder(base, quote).Build(), nil
}

func (p SwapParams) mintPrograms(ctx context.Context, client *rpc.Client) (solana.PublicKey, solana.PublicKey, error) {
	// Use the same commitment as the pool read so freshly confirmed mints are visible.
	result, err := client.GetMultipleAccountsWithOpts(ctx, []solana.PublicKey{p.BaseMint, p.QuoteMint},
		&rpc.GetMultipleAccountsOpts{Encoding: solana.EncodingBase64, Commitment: client.DefaultCommitment()})
	if err != nil {
		return solana.PublicKey{}, solana.PublicKey{}, fmt.Errorf("fetch swap mints: %w", err)
	}
	if len(result.Value) != 2 {
		return solana.PublicKey{}, solana.PublicKey{}, fmt.Errorf("expected two mint accounts, got %d", len(result.Value))
	}
	base, err := mintProgram(p.BaseMint, result.Value[0])
	if err != nil {
		return solana.PublicKey{}, solana.PublicKey{}, fmt.Errorf("base mint: %w", err)
	}
	quote, err := mintProgram(p.QuoteMint, result.Value[1])
	if err != nil {
		return solana.PublicKey{}, solana.PublicKey{}, fmt.Errorf("quote mint: %w", err)
	}
	return base, quote, nil
}

func mintProgram(address solana.PublicKey, account *rpc.Account) (solana.PublicKey, error) {
	if account == nil || account.Data == nil {
		return solana.PublicKey{}, fmt.Errorf("missing mint account %s", address)
	}
	if account.Owner != solana.TokenProgramID && account.Owner != solana.Token2022ProgramID {
		return solana.PublicKey{}, fmt.Errorf("unsupported mint owner %s for %s", account.Owner, address)
	}
	data := account.Data.GetBinary()
	// Extended Token-2022 mints are padded to the token account length,
	// then tagged as a mint. Both programs also accept plain 82-byte mints.
	const accountTypeOffset, mintType = 165, 1
	if len(data) != token.MINT_SIZE && (account.Owner != solana.Token2022ProgramID ||
		len(data) <= accountTypeOffset || data[accountTypeOffset] != mintType) {
		return solana.PublicKey{}, fmt.Errorf("invalid mint layout for %s", address)
	}
	var mint token.Mint
	if err := bin.NewBinDecoder(data[:token.MINT_SIZE]).Decode(&mint); err != nil {
		return solana.PublicKey{}, fmt.Errorf("decode mint %s: %w", address, err)
	}
	if !mint.IsInitialized {
		return solana.PublicKey{}, fmt.Errorf("uninitialized mint %s", address)
	}
	return account.Owner, nil
}

// Legacy callers do not supply config state. The program accepts this
// read-only account for every swap and requires it for some fee checks.
func (p SwapParams) legacyBuilder(baseProgram, quoteProgram solana.PublicKey) *dbc.Swap {
	ix := p.builder(baseProgram, quoteProgram)
	ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(solana.SysVarInstructionsPubkey))
	return ix
}

func (p SwapParams) builder(baseProgram, quoteProgram solana.PublicKey) *dbc.Swap {
	ix := dbc.NewSwapInstructionBuilder().
		SetParams(dbc.SwapParameters{AmountIn: p.AmountIn, MinimumAmountOut: p.MinOut}).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).
		SetConfigAccount(p.Config).
		SetPoolAccount(p.Pool).
		SetInputTokenAccountAccount(p.InputTokenAccount).
		SetOutputTokenAccountAccount(p.OutputTokenAccount).
		SetBaseVaultAccount(p.BaseVault).
		SetQuoteVaultAccount(p.QuoteVault).
		SetBaseMintAccount(p.BaseMint).
		SetQuoteMintAccount(p.QuoteMint).
		SetPayerAccount(p.Payer).
		SetTokenBaseProgramAccount(baseProgram).
		SetTokenQuoteProgramAccount(quoteProgram).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).
		SetProgramAccount(dbc.ProgramID)

	// Codama emits the read-only program ID for an unset optional account.
	if !p.ReferralTokenAccount.IsZero() && p.ReferralTokenAccount != dbc.ProgramID {
		ix.SetReferralTokenAccountAccount(p.ReferralTokenAccount)
	}
	return ix
}
