package instructions_test

import (
	"os"
	"testing"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/gagliardetto/solana-go"
)

// TestSwapQuoteLegacyLocalnet checks legacy rate limiting on one-range and twenty-range pools.
// DBC rejects new rate-limited pools. Reuse public accounts created by
// DBC, changing the schedule, activation slot and one curve's range count.
func TestSwapQuoteLegacyLocalnet(t *testing.T) {
	if address := os.Getenv("DBC_LEGACY_POOL"); address != "" {
		f := newQuoteFixture(t)
		f.exerciseLegacy(t, solana.MustPublicKeyFromBase58(address))
		return
	}
	program := os.Getenv("DBC_ACTIVATION_PROGRAM")
	if program == "" {
		t.Skip("set DBC_ACTIVATION_PROGRAM to seed the legacy validator")
	}
	dir := t.TempDir()
	var pools []solana.PublicKey
	if !t.Run("seed", func(t *testing.T) {
		for _, enabled := range []bool{false, true} {
			f := newQuoteFixture(t)
			cfg := testConfig()
			cfg.EnableFirstSwapWithMinFee = enabled
			cfg.MigrationQuoteThreshold = 120_000_000
			if enabled {
				cfg.Curve = testCurve(1)
			}
			_, mint, init := f.prepare(t, cfg)
			sendLocal(t, f.ctx, f.r, init, f.payer, mint)
			if enabled {
				for i, point := range testCurve(20) {
					f.cfg.Curve[i] = dbc.LiquidityDistributionConfig(point)
				}
			}
			s := f.snapshot(t).Pool
			s.ActivationPoint = 0
			f.cfg.PoolFees.BaseFee = dbc.BaseFeeConfig{BaseFeeMode: 2, CliffFeeNumerator: 10_000_000, FirstFactor: 10, SecondFactor: 108000, ThirdFactor: 1_000_000}
			f.exportPool(t, dir, s)
			pools = append(pools, f.pool)
		}
	}) {
		return
	}
	endpoint := seededValidator(t, program, dir)
	for i, name := range []string{"single_range", "twenty_ranges"} {
		t.Run(name, func(t *testing.T) {
			ctx, client, r, payer := localnetAt(t, endpoint)
			f := &quoteFixture{ctx: ctx, client: client, r: r, payer: payer}
			f.exerciseLegacy(t, pools[i])
		})
	}
}

func (f *quoteFixture) exerciseLegacy(t *testing.T, address solana.PublicKey) {
	t.Helper()
	f.pool = address
	state, err := f.client.GetPool(f.ctx, f.pool)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg, err = f.client.GetPoolConfig(f.ctx, state.Config)
	if err != nil {
		t.Fatal(err)
	}
	if f.cfg.PoolFees.BaseFee.BaseFeeMode != 2 || f.cfg.QuoteMint != solana.WrappedSol {
		t.Fatal("expected legacy WSOL pool")
	}
	f.fund(t, state.BaseMint)
	f.exercise(t)
}
