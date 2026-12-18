package instructions

import (
	"context"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

// CreateConfigParams supplies the accounts and parameters for a DBC config.
// Config is a fresh signer address. Payer signs and funds its rent.
type CreateConfigParams struct {
	Config           solana.PublicKey
	FeeClaimer       solana.PublicKey
	LeftoverReceiver solana.PublicKey
	QuoteMint        solana.PublicKey
	Payer            solana.PublicKey
	ConfigParameters dbc.ConfigParameters
	// Nil omits the base transfer fee. A non-nil zero rate still configures authorities.
	TransferFeeParameters *dbc.TransferFeeParameters
	// TransferHookProgram selects the Token-2022 hook variant instead of create_config2.
	TransferHookProgram solana.PublicKey
}

// CreateConfig builds create_config2 or its hook variant. It reads the quote mint
// and badge together. New configs allow 1–16 curve points and time-based
// fee schedules. Existing rate-limited pools remain tradable.
func (c *DbcClient) CreateConfig(ctx context.Context, p CreateConfigParams) (solana.Instruction, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	quote, err := c.resolveQuoteMint(ctx, p.QuoteMint)
	if err != nil {
		return nil, err
	}
	if !p.TransferHookProgram.IsZero() {
		if p.ConfigParameters.TokenType != 1 || p.TransferFeeParameters != nil {
			return nil, fmt.Errorf("hooks require Token-2022 without a base transfer fee")
		}
		ix := dbc.NewCreateConfigWithTransferHookInstructionBuilder().
			SetConfigParameters(p.ConfigParameters).SetConfigAccount(p.Config).
			SetFeeClaimerAccount(p.FeeClaimer).SetLeftoverReceiverAccount(p.LeftoverReceiver).
			SetQuoteMintAccount(p.QuoteMint).SetTransferHookProgramAccount(p.TransferHookProgram).
			SetPayerAccount(p.Payer).SetSystemProgramAccount(solana.SystemProgramID).
			SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID)
		if !quote.badge.IsZero() {
			ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(quote.badge))
		}
		return ix.ValidateAndBuild()
	}
	ix := dbc.NewCreateConfig2InstructionBuilder().
		SetConfigParameters(p.ConfigParameters).
		SetTransferFeeParameters(p.TransferFeeParameters).
		SetConfigAccount(p.Config).
		SetFeeClaimerAccount(p.FeeClaimer).
		SetLeftoverReceiverAccount(p.LeftoverReceiver).
		SetQuoteMintAccount(p.QuoteMint).
		SetPayerAccount(p.Payer).
		SetSystemProgramAccount(solana.SystemProgramID).
		SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).
		SetProgramAccount(dbc.ProgramID)

	if !quote.badge.IsZero() {
		ix.AccountMetaSlice = append(ix.AccountMetaSlice, solana.Meta(quote.badge))
	}
	return ix.ValidateAndBuild()
}

type quoteMintInfo struct {
	program solana.PublicKey
	badge   solana.PublicKey
}

// DBC accepts access-registry badges and older DBC badges. Both use the
// token_badge seed from idls/access_registry.json in the Rust repository.
func (c *DbcClient) resolveQuoteMint(ctx context.Context, mint solana.PublicKey) (quoteMintInfo, error) {
	registry := solana.MustPublicKeyFromBase58("regUFehW9oycnaV2auYyfqyYjKG1W1uLNT7rtUeemQr")
	badge, _, err := solana.FindProgramAddress([][]byte{[]byte("token_badge"), mint[:]}, registry)
	if err != nil {
		return quoteMintInfo{}, fmt.Errorf("derive registry badge: %w", err)
	}
	legacy, _, err := dbc.FindTokenBadgePDA(mint)
	if err != nil {
		return quoteMintInfo{}, fmt.Errorf("derive DBC badge: %w", err)
	}
	result, err := c.rpc.GetMultipleAccountsWithOpts(ctx, []solana.PublicKey{mint, badge, legacy},
		&rpc.GetMultipleAccountsOpts{Encoding: solana.EncodingBase64, Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		return quoteMintInfo{}, fmt.Errorf("fetch quote mint and badges: %w", err)
	}
	if len(result.Value) != 3 {
		return quoteMintInfo{}, fmt.Errorf("expected quote mint and two badge lookups, got %d accounts", len(result.Value))
	}
	program, err := mintProgram(mint, result.Value[0])
	if err != nil {
		return quoteMintInfo{}, fmt.Errorf("quote mint: %w", err)
	}
	if account := result.Value[1]; account != nil && account.Owner == registry {
		return quoteMintInfo{program: program, badge: badge}, nil
	}
	if account := result.Value[2]; account != nil && account.Owner == dbc.ProgramID {
		return quoteMintInfo{program: program, badge: legacy}, nil
	}
	return quoteMintInfo{program: program}, nil
}

func (p CreateConfigParams) validate() error {
	if p.Config.IsZero() || p.Payer.IsZero() || p.Config == p.Payer || p.QuoteMint.IsZero() {
		return fmt.Errorf("provide a quote mint and distinct config and payer signers")
	}
	cfg := p.ConfigParameters
	if len(cfg.Curve) == 0 || len(cfg.Curve) > common.MaxCurvePoint {
		return fmt.Errorf("curve requires 1 to %d points", common.MaxCurvePoint)
	}
	if cfg.PoolFees.BaseFee.BaseFeeMode == 2 {
		return fmt.Errorf("rate limiter is deprecated for new configs")
	}
	if cfg.TokenSupply != nil && p.LeftoverReceiver.IsZero() {
		return fmt.Errorf("fixed supply requires a leftover receiver")
	}
	fee := p.TransferFeeParameters
	if fee == nil {
		return nil
	}
	// TransferFeeParameters::validate and validate_transfer_fee_restrictions.
	const (
		token2022       = 1
		customizable    = 6
		compounding     = 2
		partnerWithheld = 0
		migratedCreator = 2
		migratedPartner = 3
	)
	switch {
	case cfg.TokenType != token2022:
		return fmt.Errorf("base transfer fees require Token-2022")
	case fee.TransferFeeBasisPoints > 1000:
		return fmt.Errorf("base transfer fee exceeds 1000 basis points")
	case fee.WithheldAuthority > 1 || fee.MigratedTransferFeeAuthorityOption > migratedPartner:
		return fmt.Errorf("invalid transfer fee authority")
	case fee.TransferFeeBasisPoints == 0 && fee.MigratedTransferFeeAuthorityOption < migratedCreator:
		return fmt.Errorf("a zero transfer fee requires creator or partner authority after migration")
	case (fee.WithheldAuthority == partnerWithheld || fee.MigratedTransferFeeAuthorityOption == migratedPartner) && p.FeeClaimer.IsZero():
		return fmt.Errorf("partner transfer fee authority requires a fee claimer")
	case cfg.TokenSupply == nil || cfg.TokenSupply.PreMigrationTokenSupply != cfg.TokenSupply.PostMigrationTokenSupply:
		return fmt.Errorf("transfer fees require constant token supply")
	case cfg.LockedVesting != (dbc.LockedVestingParams{}):
		return fmt.Errorf("transfer fees do not support locked vesting")
	case cfg.MigrationFeeOption != customizable || cfg.MigratedPoolFee.CollectFeeMode != compounding:
		return fmt.Errorf("transfer fees require customizable migration fees and compounding")
	}
	return nil
}
