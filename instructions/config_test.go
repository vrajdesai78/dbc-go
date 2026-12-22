package instructions_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/instructions"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

func localnet(t *testing.T) (context.Context, *instructions.DbcClient, *rpc.Client, *solana.Wallet) {
	t.Helper()
	endpoint := os.Getenv("DBC_LOCALNET_RPC")
	if endpoint == "" {
		t.Skip("set DBC_LOCALNET_RPC to a local validator with DBC loaded")
	}
	return localnetAt(t, endpoint)
}

func localnetAt(t *testing.T, endpoint string) (context.Context, *instructions.DbcClient, *rpc.Client, *solana.Wallet) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	client, err := instructions.NewDbcClient(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	r := rpc.NewWithCommitment(endpoint, rpc.CommitmentConfirmed)
	t.Cleanup(func() { r.Close() })
	payer := solana.NewWallet()
	sig, err := r.RequestAirdrop(ctx, payer.PublicKey(), solana.LAMPORTS_PER_SOL, rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	waitConfirmed(t, ctx, r, sig)

	return ctx, client, r, payer
}

// TestCreateConfigLocalnet checks config readback with absent, zero and nonzero transfer fees.
func TestCreateConfigLocalnet(t *testing.T) {
	ctx, client, r, payer := localnet(t)
	for _, tc := range []struct {
		name string
		fee  *dbc.TransferFeeParameters
	}{
		{"SPL", nil},
		{"Token-2022 fee", &dbc.TransferFeeParameters{TransferFeeBasisPoints: 100, WithheldAuthority: 1, MigratedTransferFeeAuthorityOption: 3}},
		{"Token-2022 zero fee", &dbc.TransferFeeParameters{MigratedTransferFeeAuthorityOption: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := solana.NewWallet()
			cfg := testConfig()
			if tc.fee != nil {
				cfg.TokenType = 1
				cfg.TokenSupply = &dbc.TokenSupplyParams{PreMigrationTokenSupply: 100_000_000_000, PostMigrationTokenSupply: 100_000_000_000}
				cfg.MigrationFeeOption = 6
				cfg.MigratedPoolFee = dbc.MigratedPoolFee{CollectFeeMode: 2, PoolFeeBps: 100}
				cfg.CompoundingFeeBps = 5000
				cfg.PoolFees.DynamicFee = &dbc.DynamicFeeParameters{
					BinStep:      1,
					BinStepU128:  bin.Uint128{Lo: 1_844_674_407_370_955},
					FilterPeriod: 10, DecayPeriod: 120, ReductionFactor: 5000,
					VariableFeeControl: 100, MaxVolatilityAccumulator: 100_000,
				}
			}
			params := instructions.CreateConfigParams{
				Config: config.PublicKey(), FeeClaimer: payer.PublicKey(), LeftoverReceiver: payer.PublicKey(),
				Payer: payer.PublicKey(), QuoteMint: solana.WrappedSol, ConfigParameters: cfg, TransferFeeParameters: tc.fee,
			}
			if tc.fee != nil {
				invalid := params
				invalid.TransferFeeParameters = &dbc.TransferFeeParameters{TransferFeeBasisPoints: 1001}
				if _, err := client.CreateConfig(ctx, invalid); err == nil {
					t.Fatal("accepted a transfer fee above 1000 basis points")
				}
			}
			ix, err := client.CreateConfig(ctx, params)
			if err != nil {
				t.Fatal(err)
			}
			sendLocal(t, ctx, r, []solana.Instruction{ix}, payer, config)
			got, err := instructions.GetPoolConfig(ctx, config.PublicKey(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got.QuoteMint != params.QuoteMint || got.FeeClaimer != params.FeeClaimer || got.LeftoverReceiver != params.LeftoverReceiver ||
				got.MigrationQuoteThreshold != cfg.MigrationQuoteThreshold || got.TokenType != cfg.TokenType ||
				got.SqrtStartPrice.Hi != 1 || got.Curve[0].Liquidity.Hi != cfg.Curve[0].Liquidity.Hi ||
				got.CreatorTradingFeePercentage != 25 || got.EnableFirstSwapWithMinFee != 1 {
				t.Fatal("config readback differs from instruction")
			}
			if tc.fee == nil {
				if got.TransferFeeFlag != 0 || got.FixedTokenSupplyFlag != 0 || got.PoolFees.DynamicFee.Initialized != 0 {
					t.Fatal("unexpected optional parameters")
				}
			} else if got.TransferFeeFlag != 1 || got.TransferFeeBasisPoints != tc.fee.TransferFeeBasisPoints ||
				got.TransferFeeWithheldAuthority != tc.fee.WithheldAuthority || got.MigratedTransferFeeAuthorityOption != tc.fee.MigratedTransferFeeAuthorityOption ||
				got.PreMigrationTokenSupply != cfg.TokenSupply.PreMigrationTokenSupply || got.PoolFees.DynamicFee.VariableFeeControl != 100 || got.MigratedCompoundingFeeBps != cfg.CompoundingFeeBps {
				t.Fatal("optional parameters did not round-trip")
			}
		})
	}
}

func waitConfirmed(t *testing.T, ctx context.Context, r *rpc.Client, sig solana.Signature) {
	t.Helper()
	for {
		result, err := r.GetSignatureStatuses(ctx, false, sig)
		if err != nil {
			t.Fatal(err)
		}
		if status := result.Value[0]; status != nil {
			if status.Err != nil {
				t.Fatalf("%s failed: %v", sig, status.Err)
			}
			if status.ConfirmationStatus == rpc.ConfirmationStatusConfirmed || status.ConfirmationStatus == rpc.ConfirmationStatusFinalized {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func testConfig() dbc.ConfigParameters {
	return dbc.ConfigParameters{
		PoolFees:        dbc.PoolFeeParameters{BaseFee: dbc.BaseFeeParameters{CliffFeeNumerator: 10_000_000}},
		MigrationOption: 1, // DAMM v2
		TokenDecimal:    9,
		CreatorPermanentLockedLiquidityPercentage: 100,
		MigrationQuoteThreshold:                   10_000_000_000,
		SqrtStartPrice:                            bin.Uint128{Hi: 1},
		CreatorTradingFeePercentage:               25,
		EnableFirstSwapWithMinFee:                 true,
		Curve: []dbc.LiquidityDistributionParameters{
			{SqrtPrice: bin.Uint128{Hi: 2}, Liquidity: bin.Uint128{Hi: 100_000_000_000}},
		},
	}
}

func signedLocal(t *testing.T, ctx context.Context, r *rpc.Client, ixs []solana.Instruction, payer *solana.Wallet, signers ...*solana.Wallet) *solana.Transaction {
	t.Helper()
	hash, err := r.GetLatestBlockhash(ctx, rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := solana.NewTransaction(ixs, hash.Value.Blockhash, solana.TransactionPayer(payer.PublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
		if key == payer.PublicKey() {
			return &payer.PrivateKey
		}
		for _, s := range signers {
			if key == s.PublicKey() {
				return &s.PrivateKey
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func sendLocal(t *testing.T, ctx context.Context, r *rpc.Client, ixs []solana.Instruction, payer *solana.Wallet, signers ...*solana.Wallet) solana.Signature {
	t.Helper()
	tx := signedLocal(t, ctx, r, ixs, payer, signers...)
	sig, err := r.SendTransactionWithOpts(ctx, tx, rpc.TransactionOpts{PreflightCommitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	waitConfirmed(t, ctx, r, sig)
	t.Logf("confirmed %s", sig)
	return sig
}

// Split one constant-liquidity range into equal-price steps followed by
// the original endpoint. Each step costs exactly 2^37 / 2^16 quote units.
func testCurve(points int) []dbc.LiquidityDistributionParameters {
	if points == 0 {
		return nil
	}
	curve := make([]dbc.LiquidityDistributionParameters, points)
	for i := range curve {
		curve[i].SqrtPrice = bin.Uint128{Hi: 1, Lo: uint64(i+1) << 48}
		curve[i].Liquidity = bin.Uint128{Hi: 1 << 37}
	}
	curve[points-1].SqrtPrice = bin.Uint128{Hi: 2}
	return curve
}

// TestCreateConfigLimitsLocalnet compares SDK and program rejection of invalid curves and deprecated rate limiters.
func TestCreateConfigLimitsLocalnet(t *testing.T) {
	ctx, client, r, payer := localnet(t)
	owner, key := payer.PublicKey(), solana.NewWallet()
	cfg := testConfig()
	cfg.Curve = testCurve(16)
	params := instructions.CreateConfigParams{
		Config: key.PublicKey(), Payer: owner, FeeClaimer: owner, LeftoverReceiver: owner,
		QuoteMint: solana.WrappedSol, ConfigParameters: cfg,
	}
	valid, err := client.CreateConfig(ctx, params)
	if err != nil {
		t.Fatal(err)
	}

	// Use the same fresh config signer for simulations, then submit the valid config.
	for _, tc := range []struct {
		name                   string
		points                 int
		rateLimited            bool
		sdkError, programError string
	}{
		{"empty", 0, false, "1 to 16", "InvalidCurve"},
		{"17 points", 17, false, "1 to 16", "InvalidCurve"},
		{"20 points", 20, false, "1 to 16", "InvalidCurve"},
		{"rate limiter", 1, true, "rate limiter", "DeprecatedBaseFeeMode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := params
			invalid.ConfigParameters.Curve = testCurve(tc.points)
			if tc.rateLimited {
				invalid.ConfigParameters.PoolFees.BaseFee = dbc.BaseFeeParameters{
					BaseFeeMode: 2, CliffFeeNumerator: 10_000_000, FirstFactor: 10, SecondFactor: 108000, ThirdFactor: 1_000_000,
				}
			}
			ix, err := client.CreateConfig(ctx, invalid)
			if ix != nil || err == nil || !strings.Contains(err.Error(), tc.sdkError) {
				t.Fatalf("expected SDK rejection %q, got %v", tc.sdkError, err)
			}

			// Bypass SDK validation to check the binary's rejection independently.
			raw := dbc.NewCreateConfig2InstructionBuilder().SetConfigParameters(invalid.ConfigParameters).SetTransferFeeParameters(nil)
			if err := raw.SetAccounts(valid.Accounts()); err != nil {
				t.Fatal(err)
			}
			tx := signedLocal(t, ctx, r, []solana.Instruction{raw.Build()}, payer, key)
			sim, err := r.SimulateTransactionWithOpts(ctx, tx, &rpc.SimulateTransactionOpts{Commitment: rpc.CommitmentConfirmed, SigVerify: true})
			if err != nil {
				t.Fatal(err)
			}
			if sim.Value.Err == nil || !strings.Contains(strings.Join(sim.Value.Logs, " "), tc.programError) {
				t.Fatalf("expected %s, got %v: %v", tc.programError, sim.Value.Err, sim.Value.Logs)
			}
		})
	}
	sendLocal(t, ctx, r, []solana.Instruction{valid}, payer, key)
	got, err := client.GetPoolConfig(ctx, key.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Curve) != 20 {
		t.Fatalf("stored curve has %d slots", len(got.Curve))
	}
	for i, point := range cfg.Curve {
		if got.Curve[i].SqrtPrice.BigInt().Cmp(point.SqrtPrice.BigInt()) != 0 || got.Curve[i].Liquidity.BigInt().Cmp(point.Liquidity.BigInt()) != 0 {
			t.Fatalf("point %d differs", i+1)
		}
	}
}
