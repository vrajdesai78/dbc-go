package instructions

import (
	"context"
	"fmt"
	"unicode/utf8"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
)

// PartnerMetadataParams defines the public profile keyed by the fee claimer.
type PartnerMetadataParams struct {
	Payer, FeeClaimer   solana.PublicKey
	Name, Website, Logo string
}

// CreatePartnerMetadata builds a one-time registration signed by Payer and FeeClaimer.
func (c *DbcClient) CreatePartnerMetadata(p PartnerMetadataParams) (solana.Instruction, error) {
	if p.Payer.IsZero() || p.FeeClaimer.IsZero() || !utf8.ValidString(p.Name) || !utf8.ValidString(p.Website) || !utf8.ValidString(p.Logo) {
		return nil, fmt.Errorf("partner metadata requires signers and UTF-8 strings")
	}
	key, _, err := dbc.FindPartnerMetadataPDA(p.FeeClaimer)
	if err != nil {
		return nil, err
	}
	return dbc.NewCreatePartnerMetadataInstructionBuilder().SetName(p.Name).SetWebsite(p.Website).SetLogo(p.Logo).
		SetPartnerMetadataAccount(key).SetPayerAccount(p.Payer).SetFeeClaimerAccount(p.FeeClaimer).
		SetSystemProgramAccount(solana.SystemProgramID).SetEventAuthorityAccount(helpers.DeriveEventAuthorityPDA()).SetProgramAccount(dbc.ProgramID).ValidateAndBuild()
}

// GetPartnerMetadata reads the DBC profile registered by a fee claimer.
func (c *DbcClient) GetPartnerMetadata(ctx context.Context, feeClaimer solana.PublicKey) (*dbc.PartnerMetadata, error) {
	key, _, err := dbc.FindPartnerMetadataPDA(feeClaimer)
	if err != nil {
		return nil, err
	}
	data, err := getAccountData(ctx, key, c.rpc)
	if err != nil {
		return nil, err
	}
	var profile dbc.PartnerMetadata
	if err := bin.NewBorshDecoder(data).Decode(&profile); err != nil {
		return nil, err
	}
	if profile.FeeClaimer != feeClaimer {
		return nil, fmt.Errorf("partner address mismatch")
	}
	return &profile, nil
}
