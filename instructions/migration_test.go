package instructions_test

import (
	"strings"
	"testing"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestPartnerMetadataLocalnet registers a partner and reads back its public profile.
func TestPartnerMetadataLocalnet(t *testing.T) {
	ctx, c, r, payer := localnet(t)
	owner := payer.PublicKey()
	p := instructions.PartnerMetadataParams{Payer: owner, FeeClaimer: owner, Name: "Example", Website: "https://example.org", Logo: "https://example.org/logo.png"}
	ix, err := c.CreatePartnerMetadata(p)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{ix}, payer)
	got, err := c.GetPartnerMetadata(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != p.Name || got.Website != p.Website || got.Logo != p.Logo {
		t.Fatalf("wrong profile: %+v", got)
	}
}

// TestMigrationLocalnet verifies migration eligibility, DAMM v2 pool ownership and both roles’ withdrawals.
func TestMigrationLocalnet(t *testing.T) {
	f := newQuoteFixture(t)
	owner := f.payer.PublicKey()
	// Rust flash_rent fronts rent from the DBC authority, then reimburses it from the payer.
	sig, err := f.r.RequestAirdrop(f.ctx, helpers.DerivePoolAuthorityPDA(), solana.LAMPORTS_PER_SOL, rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	waitConfirmed(t, f.ctx, f.r, sig)
	cfg := testConfig()
	cfg.MigrationQuoteThreshold = 100_000_000
	cfg.MigrationFee = dbc.MigrationFee{FeePercentage: 2, CreatorFeePercentage: 25}
	f.create(t, cfg)
	pools, err := f.client.GetPoolsByCreator(f.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(pools) != 1 || pools[0].Address != f.pool {
		t.Fatal("wrong creator list")
	}
	first, second := solana.NewWallet(), solana.NewWallet()
	params := instructions.MigrateToDammV2Params{Pool: f.pool, Payer: owner, FirstPositionMint: first.PublicKey(), SecondPositionMint: second.PublicKey()}
	if _, err := f.client.MigrateToDammV2(f.ctx, params); err == nil {
		t.Fatal("premature migration")
	}
	// Each small exact-out buy rounds its quote cost up. The accumulated
	// rounding leaves real quote tokens above the threshold at completion.
	for range 8 {
		buy := f.snapshot(t)
		buy.Mode, buy.Amount = instructions.ExactOut, 1000
		f.trade(t, buy, false)
	}
	p := f.snapshot(t)
	p.Amount, p.Mode = 150_000_000, instructions.PartialFill
	f.trade(t, p, false)
	reserve := f.snapshot(t).Pool.QuoteReserve
	if reserve < cfg.MigrationQuoteThreshold+5 {
		t.Fatalf("expected positive surplus for both roles, reserve %d", reserve)
	}
	surplus := reserve - cfg.MigrationQuoteThreshold
	shared := surplus * 80 / 100
	creator := shared * uint64(cfg.CreatorTradingFeePercentage) / 100
	shares := [2]uint64{shared - creator, creator}
	ixs, err := f.client.MigrateToDammV2(f.ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, f.ctx, f.r, ixs, f.payer, first, second)
	destination := ixs[1].Accounts()[4].PublicKey
	account, err := f.r.GetAccountInfoWithOpts(f.ctx, destination, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if account.Value.Owner.String() != common.DammV2ProgramID {
		t.Fatal("wrong DAMM pool owner")
	}
	if f.snapshot(t).Pool.IsMigrated == 0 {
		t.Fatal("not migrated")
	}
	for role, want := range []uint64{1_500_000, 500_000} {
		req := instructions.WithdrawalParams{Pool: f.pool, Signer: owner, Role: instructions.WithdrawalRole(role)}
		before := f.balance(t, f.quote)
		ixs, err := f.client.WithdrawMigrationFee(f.ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		sendLocal(t, f.ctx, f.r, ixs, f.payer)
		if got := f.balance(t, f.quote) - before; got != want {
			t.Fatalf("migration fee %d, want %d", got, want)
		}
		before = f.balance(t, f.quote)
		ixs, err = f.client.WithdrawSurplus(f.ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		sendLocal(t, f.ctx, f.r, ixs, f.payer)
		if got := f.balance(t, f.quote) - before; got != shares[role] {
			t.Fatalf("role %d surplus = %d, want %d", role, got, shares[role])
		}
		tx := signedLocal(t, f.ctx, f.r, ixs, f.payer)
		sim, err := f.r.SimulateTransactionWithOpts(f.ctx, tx, &rpc.SimulateTransactionOpts{SigVerify: true, Commitment: rpc.CommitmentConfirmed})
		if err != nil {
			t.Fatal(err)
		}
		if sim.Value.Err == nil || !strings.Contains(strings.Join(sim.Value.Logs, " "), "SurplusHasBeenWithdraw") {
			t.Fatalf("unexpected repeat withdrawal result: %v", sim.Value.Logs)
		}
	}
	state := f.snapshot(t).Pool
	// The protocol's share remains in the vault with unclaimed fees.
	fees := state.ProtocolQuoteFee + state.CreatorQuoteFee + state.PartnerQuoteFee + state.ProtocolMigrationQuoteFeeAmount
	if got, want := f.balance(t, state.QuoteVault), fees+(surplus-shared); got != want {
		t.Fatalf("remaining quote vault = %d, want fees %d plus protocol surplus %d", got, fees, surplus-shared)
	}
	if state.IsCreatorWithdrawSurplus == 0 || state.IsPartnerWithdrawSurplus == 0 {
		t.Fatal("missing surplus flags")
	}
}

// TestCurveBuildersLocalnet creates and trades on both supply-based and market-cap-based curves.
func TestCurveBuildersLocalnet(t *testing.T) {
	const supply = 100_000_000_000
	cfg := testConfig()
	cfg.MigrationQuoteThreshold = 25_000_000_000
	share, err := instructions.BuildCurve(cfg, supply, 2500)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := instructions.BuildCurveWithMarketCap(cfg, supply, 10_000_000_000, 90_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if caps.MigrationQuoteThreshold != 22_500_000_000 || share.Curve[0].SqrtPrice.Hi != 1 || share.Curve[0].SqrtPrice.Lo != 0 {
		t.Fatal("unexpected curve targets")
	}
	for _, built := range []dbc.ConfigParameters{share, caps} {
		f := newQuoteFixture(t)
		f.create(t, built)
		if f.cfg.MigrationSqrtPrice != built.Curve[0].SqrtPrice || f.cfg.SqrtStartPrice != built.SqrtStartPrice || f.cfg.PreMigrationTokenSupply != supply {
			t.Fatal("curve readback differs")
		}
		p := f.snapshot(t)
		p.Amount = 10_000_000
		f.trade(t, p, false)
	}
}

// TestCurveBuilderBounds rejects infeasible migration shares, flat market caps and zero supply.
func TestCurveBuilderBounds(t *testing.T) {
	cfg := testConfig()
	for _, bps := range []uint16{0, 6000, 10000} {
		if _, err := instructions.BuildCurve(cfg, 100_000_000_000, bps); err == nil {
			t.Fatalf("accepted invalid migration share %d", bps)
		}
	}
	if _, err := instructions.BuildCurveWithMarketCap(cfg, 1000, 100, 100); err == nil {
		t.Fatal("accepted flat market cap")
	}
	if _, err := instructions.BuildCurveWithMarketCap(cfg, 0, 10, 100); err == nil {
		t.Fatal("accepted zero supply")
	}
}
