package instructions

import (
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
)

// ClaimPartnerTradingFee builds an offline partner claim for two classic SPL mints.
func ClaimPartnerTradingFee(
	config solana.PublicKey,
	pool solana.PublicKey,
	tokenAAccount solana.PublicKey,
	tokenBAccount solana.PublicKey,
	baseVault solana.PublicKey,
	quoteVault solana.PublicKey,
	baseMint solana.PublicKey,
	quoteMint solana.PublicKey,
	feeClaimer solana.PublicKey,
	maxAmountA uint64,
	maxAmountB uint64,
) solana.Instruction {
	a := claimAccounts{
		config: config, pool: pool, baseAccount: tokenAAccount, quoteAccount: tokenBAccount,
		baseVault: baseVault, quoteVault: quoteVault, baseMint: baseMint, quoteMint: quoteMint,
		baseProgram: solana.TokenProgramID, quoteProgram: solana.TokenProgramID,
	}
	return a.partnerClaim(feeClaimer, maxAmountA, maxAmountB)
}

func (a claimAccounts) partnerClaim(claimer solana.PublicKey, base, quote uint64) solana.Instruction {
	return dbc.NewClaimTradingFeeInstructionBuilder().
		SetMaxAmountA(base).SetMaxAmountB(quote).
		SetPoolAuthorityAccount(helpers.DerivePoolAuthorityPDA()).SetConfigAccount(a.config).SetPoolAccount(a.pool).
		SetTokenAAccountAccount(a.baseAccount).SetTokenBAccountAccount(a.quoteAccount).
		SetBaseVaultAccount(a.baseVault).SetQuoteVaultAccount(a.quoteVault).
		SetBaseMintAccount(a.baseMint).SetQuoteMintAccount(a.quoteMint).
		SetFeeClaimerAccount(claimer).
		SetTokenBaseProgramAccount(a.baseProgram).SetTokenQuoteProgramAccount(a.quoteProgram).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID).Build()
}
