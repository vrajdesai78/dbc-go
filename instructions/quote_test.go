package instructions_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
	"github.com/gagliardetto/solana-go/sysvar"
)

// TestSwapQuoteLocalnet compares quotes with executed trades across schedules, fee collection modes and referrals.
func TestSwapQuoteLocalnet(t *testing.T) {
	for mode, name := range []string{"linear", "exponential"} {
		for collect := range 2 {
			for _, minimum := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/collect%d/minimum%t", name, collect, minimum), func(t *testing.T) {
					t.Parallel()
					f := newQuoteFixture(t)
					f.create(t, quoteConfig(uint8(mode), uint8(collect), minimum))
					f.exercise(t)
				})
			}
		}
	}
}

func quoteConfig(mode, collect uint8, minimum bool) dbc.ConfigParameters {
	cfg := testConfig()
	cfg.ActivationType = mode // linear uses slots, exponential uses seconds
	cfg.CollectFeeMode = collect
	cfg.EnableFirstSwapWithMinFee = minimum
	cfg.MigrationQuoteThreshold = 120_000_000
	cfg.PoolFees.BaseFee = dbc.BaseFeeParameters{
		CliffFeeNumerator: 10_000_000, BaseFeeMode: mode,
		FirstFactor: 2, SecondFactor: 6, ThirdFactor: 1_000_000,
	}
	if mode == 1 {
		cfg.PoolFees.BaseFee.SecondFactor = 3
		cfg.PoolFees.BaseFee.ThirdFactor = 1000
		cfg.PoolFees.DynamicFee = &dbc.DynamicFeeParameters{
			BinStep: 1, BinStepU128: bin.Uint128{Lo: 1_844_674_407_370_955},
			FilterPeriod: 10, DecayPeriod: 120, ReductionFactor: 5000,
			VariableFeeControl: 100, MaxVolatilityAccumulator: 100_000,
		}
	}
	// The first buy crosses the boundary at sqrt price 2.
	cfg.Curve[0].Liquidity = bin.Uint128{Hi: 20_000_000}
	cfg.Curve = append(cfg.Curve, dbc.LiquidityDistributionParameters{
		SqrtPrice: bin.Uint128{Hi: 3}, Liquidity: bin.Uint128{Hi: 100_000_000_000},
	})
	return cfg
}

type quoteFixture struct {
	legacy                               bool
	ctx                                  context.Context
	client                               *instructions.DbcClient
	r                                    *rpc.Client
	payer                                *solana.Wallet
	pool, base, quote, refBase, refQuote solana.PublicKey
	cfg                                  *common.PoolConfig
}

func newQuoteFixture(t *testing.T) *quoteFixture {
	ctx, client, r, payer := localnet(t)
	return &quoteFixture{ctx: ctx, client: client, r: r, payer: payer}
}

func (f *quoteFixture) create(t *testing.T, cfg dbc.ConfigParameters) {
	_, mint, init := f.prepare(t, cfg)
	sendLocal(t, f.ctx, f.r, init, f.payer, mint)
	f.fund(t, mint.PublicKey())
}

func (f *quoteFixture) prepare(t *testing.T, cfg dbc.ConfigParameters) (solana.PublicKey, *solana.Wallet, []solana.Instruction) {
	owner := f.payer.PublicKey()
	key, mint := solana.NewWallet(), solana.NewWallet()
	ix, err := f.client.CreateConfig(f.ctx, instructions.CreateConfigParams{Payer: owner, Config: key.PublicKey(), FeeClaimer: owner, LeftoverReceiver: owner, QuoteMint: solana.WrappedSol, ConfigParameters: cfg})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, f.ctx, f.r, []solana.Instruction{ix}, f.payer, key)
	f.cfg, err = f.client.GetPoolConfig(f.ctx, key.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	init, err := f.client.CreatePool(f.ctx, instructions.CreatePoolParams{Config: key.PublicKey(), BaseMint: mint.PublicKey(), Payer: owner, PoolCreator: owner, Name: "Quote", Symbol: "Q", URI: "https://example.org/q"})
	if err != nil {
		t.Fatal(err)
	}
	f.pool = helpers.DeriveDbcPoolPDA(solana.WrappedSol, mint.PublicKey(), key.PublicKey())
	return key.PublicKey(), mint, init
}

func (f *quoteFixture) fund(t *testing.T, mint solana.PublicKey) {
	owner, ref := f.payer.PublicKey(), solana.NewWallet().PublicKey()
	var ixs []solana.Instruction
	create := func(w, m solana.PublicKey) solana.PublicKey {
		a, _, err := solana.FindAssociatedTokenAddress(w, m)
		if err != nil {
			t.Fatal(err)
		}
		ixs = append(ixs, ata.NewCreateInstruction(owner, w, m).Build())
		return a
	}
	f.quote, f.base = create(owner, solana.WrappedSol), create(owner, mint)
	f.refQuote, f.refBase = create(ref, solana.WrappedSol), create(ref, mint)
	ixs = append(ixs, system.NewTransferInstruction(300_000_000, owner, f.quote).Build(), token.NewSyncNativeInstruction(f.quote).Build())
	sendLocal(t, f.ctx, f.r, ixs, f.payer)
}

func (f *quoteFixture) snapshot(t *testing.T) instructions.SwapQuoteParams {
	pool, err := f.client.GetPool(f.ctx, f.pool)
	if err != nil {
		t.Fatal(err)
	}
	return f.params(t, pool)
}

func (f *quoteFixture) params(t *testing.T, pool *common.Pool) instructions.SwapQuoteParams {
	info, err := f.r.GetAccountInfoWithOpts(f.ctx, solana.SysVarClockPubkey, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	clock, err := sysvar.DecodeClock(info.Value.Data.GetBinary())
	if err != nil {
		t.Fatal(err)
	}
	return instructions.SwapQuoteParams{Pool: pool, Config: f.cfg, CurrentSlot: clock.Slot, CurrentTimestamp: uint64(clock.UnixTimestamp), SlippageBps: 75}
}

func (f *quoteFixture) waitPeriod(t *testing.T, period uint64) instructions.SwapQuoteParams {
	fee := f.cfg.PoolFees.BaseFee
	for {
		p := f.snapshot(t)
		point := p.CurrentSlot
		if f.cfg.ActivationType == 1 {
			point = p.CurrentTimestamp
		}
		if point < p.Pool.ActivationPoint {
			time.Sleep(150 * time.Millisecond)
			continue
		}
		elapsed := (point - p.Pool.ActivationPoint) / fee.SecondFactor
		if elapsed >= period {
			t.Logf("activation %d, quote point %d, period %d", p.Pool.ActivationPoint, point, elapsed)
			if elapsed > period && period < uint64(fee.FirstFactor) {
				t.Fatal("missed middle fee period")
			}
			return p
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (f *quoteFixture) exercise(t *testing.T) {
	p := f.snapshot(t)
	p.Amount = 50_000_000
	if f.cfg.PoolFees.BaseFee.BaseFeeMode != 2 {
		early := p
		early.CurrentSlot, early.CurrentTimestamp = p.Pool.ActivationPoint-1, p.Pool.ActivationPoint-1
		if _, err := f.client.SwapQuote(early); err == nil {
			t.Fatal("accepted pre-activation quote")
		}
	}
	first := f.trade(t, p, false)
	fee := f.cfg.PoolFees.BaseFee
	if fee.BaseFeeMode == 2 {
		legacy := *f
		legacy.legacy = true
		buy := legacy.snapshot(t)
		buy.Amount, buy.HasReferral = 3_000_000, true
		if buy.CurrentSlot-buy.Pool.ActivationPoint > fee.SecondFactor {
			t.Fatal("rate limiter expired")
		}
		legacy.trade(t, buy, false)
	}
	if fee.BaseFeeMode == 2 && f.cfg.Curve[19].Liquidity.BigInt().Sign() != 0 {
		// f.trade also checks that the confirmed on-chain price matches this quote.
		if first.NextSqrtPrice.BigInt().Cmp(f.cfg.Curve[18].SqrtPrice.BigInt()) <= 0 {
			t.Fatal("first buy did not enter the twentieth liquidity range")
		}
	}
	if fee.BaseFeeMode != 2 {
		// Execute a buy after one reduction, then wait for the final rate.
		p = f.waitPeriod(t, 1)
		p.Amount = 10_000_001
		f.trade(t, p, false)
		p = f.waitPeriod(t, uint64(fee.FirstFactor))
		if f.cfg.PoolFees.DynamicFee.Initialized != 0 && p.Pool.VolatilityTracker.VolatilityAccumulator.BigInt().Sign() == 0 {
			t.Fatal("dynamic fee did not activate")
		}
	}
	for _, ref := range []bool{false, true} {
		for mode := instructions.ExactIn; mode <= instructions.ExactOut; mode++ {
			for direction := instructions.Buy; direction <= instructions.Sell; direction++ {
				p = f.snapshot(t)
				p.Amount, p.Mode, p.Direction, p.HasReferral = 2_000_000+uint64(mode), mode, direction, ref
				if direction == instructions.Sell {
					p.Amount = 200_000 + uint64(mode)
				}
				// Legacy rate limiting requires quote collection. Check the
				// 24 impossible combinations against copies of live snapshots.
				if fee.BaseFeeMode == 0 && f.cfg.CollectFeeMode == 1 {
					invalid, cfg := p, *p.Config
					cfg.PoolFees.BaseFee = dbc.BaseFeeConfig{BaseFeeMode: 2, CliffFeeNumerator: 10_000_000, FirstFactor: 10, SecondFactor: 108000, ThirdFactor: 1_000_000}
					invalid.Config = &cfg
					if _, err := f.client.SwapQuote(invalid); err == nil {
						t.Fatal("accepted output collection with legacy limiter")
					}
				}
				f.trade(t, p, !ref && direction == instructions.Buy)
			}
		}
	}
	p = f.snapshot(t)
	p.Amount = 200_000_000
	if _, err := f.client.SwapQuote(p); !errors.Is(err, instructions.ErrInsufficientLiquidity) {
		t.Fatalf("expected liquidity error, got %v", err)
	}
	p.Mode = instructions.PartialFill
	p.HasReferral = true
	q := f.trade(t, p, false)
	if q.AmountIn >= p.Amount || q.NextSqrtPrice.BigInt().Cmp(f.cfg.MigrationSqrtPrice.BigInt()) != 0 {
		t.Fatal("expected partial fill to migration price")
	}
	completed := f.snapshot(t)
	completed.Amount = 1_000_000
	if _, err := f.client.SwapQuote(completed); !errors.Is(err, instructions.ErrPoolCompleted) {
		t.Fatal("accepted completed pool")
	}
}

func (f *quoteFixture) balance(t *testing.T, a solana.PublicKey) uint64 {
	if a.IsZero() {
		return 0
	}
	b, err := f.r.GetTokenAccountBalance(f.ctx, a, rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(b.Value.Amount, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *quoteFixture) trade(t *testing.T, p instructions.SwapQuoteParams, reject bool) instructions.SwapQuoteResult {
	t.Helper()
	q, _ := f.execute(t, p, reject, nil)
	return q
}

func (f *quoteFixture) execute(t *testing.T, p instructions.SwapQuoteParams, reject bool, prefix []solana.Instruction, signers ...*solana.Wallet) (instructions.SwapQuoteResult, solana.Signature) {
	t.Helper()
	poolCopy, configCopy := *p.Pool, *p.Config
	q, err := f.client.SwapQuote(p)
	if *p.Pool != poolCopy || *p.Config != configCopy {
		t.Fatal("quote modified caller snapshot")
	}
	if err != nil {
		t.Fatalf("mode %d direction %d: %v", p.Mode, p.Direction, err)
	}
	in, out, ref := f.quote, f.base, f.refQuote
	if p.Direction == instructions.Sell {
		in, out = out, in
	} else if f.cfg.CollectFeeMode == 1 {
		ref = f.refBase
	}
	if !p.HasReferral {
		ref = solana.PublicKey{}
	}
	before := p.Pool
	build := func(limit uint64) []solana.Instruction {
		t.Helper()
		params := instructions.SwapParams{
			Pool: f.pool, Payer: f.payer.PublicKey(), Direction: p.Direction, Mode: p.Mode,
			ReferralTokenAccount: ref, KeepWrappedSOL: true,
		}
		if p.BundledInitialization {
			params.BundledInitialization = true
			params.Config, params.BaseMint = before.Config, before.BaseMint
			params.InputTokenAccount = in
		}
		if p.Mode == instructions.ExactOut {
			params.AmountOut, params.MaxIn = p.Amount, limit
		} else {
			params.AmountIn, params.MinOut = p.Amount, limit
		}
		if f.legacy {
			if p.Mode != instructions.ExactIn {
				t.Fatal("legacy swap requires exact input")
			}
			params.Config, params.BaseMint, params.QuoteMint = before.Config, before.BaseMint, f.cfg.QuoteMint
			params.BaseVault, params.QuoteVault = before.BaseVault, before.QuoteVault
			params.InputTokenAccount, params.OutputTokenAccount = in, out
			if p.BundledInitialization {
				// The mint only exists after the preceding initialization executes.
				ix := instructions.Swap(before.Config, f.pool, in, out, before.BaseVault, before.QuoteVault, before.BaseMint, f.cfg.QuoteMint, params.Payer, ref, p.Amount, limit)
				return []solana.Instruction{ata.NewCreateInstruction(params.Payer, params.Payer, before.BaseMint).Build(), ix}
			}
			ix, err := instructions.SwapWithRPC(f.ctx, f.r, params)
			if err != nil {
				t.Fatal(err)
			}
			return []solana.Instruction{ix}
		}
		ixs, err := f.client.Swap(f.ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		ix := ixs[len(ixs)-1]
		data, err := ix.Data()
		if err != nil || len(data) != 25 || !bytes.Equal(data[:8], dbc.Swap2Discriminator) ||
			binary.LittleEndian.Uint64(data[8:]) != p.Amount || binary.LittleEndian.Uint64(data[16:]) != limit || data[24] != byte(p.Mode) {
			t.Fatalf("unexpected swap2 bytes %x: %v", data, err)
		}
		accounts := ix.Accounts()
		wantRef := ref
		if wantRef.IsZero() {
			wantRef = dbc.ProgramID
		}
		if accounts[3].PublicKey != in || accounts[4].PublicKey != out || accounts[12].PublicKey != wantRef || accounts[12].IsWritable != p.HasReferral {
			t.Fatal("wrong swap2 input, output or referral")
		}
		return ixs
	}
	limit, bad := q.MinimumAmountOut, q.AmountOut+1
	if p.Mode == instructions.ExactOut {
		limit, bad = q.MaximumAmountIn, q.AmountIn-1
		if q.MaximumAmountIn != q.AmountIn*10075/10000 {
			t.Fatal("wrong maximum input")
		}
	} else if q.MinimumAmountOut != q.AmountOut*9925/10000 {
		t.Fatal("wrong minimum output")
	}
	if reject {
		tx := signedLocal(t, f.ctx, f.r, build(bad), f.payer)
		sim, err := f.r.SimulateTransactionWithOpts(f.ctx, tx, &rpc.SimulateTransactionOpts{SigVerify: true, Commitment: rpc.CommitmentConfirmed})
		if err != nil {
			t.Fatal(err)
		}
		if sim.Value.Err == nil || !strings.Contains(strings.Join(sim.Value.Logs, " "), "Slippage") {
			t.Fatalf("expected slippage rejection: %v", sim.Value.Logs)
		}
	}
	inputBefore, referralBefore := f.balance(t, in), f.balance(t, ref)
	var outputBefore uint64
	if !p.BundledInitialization {
		outputBefore = f.balance(t, out)
	}
	sig := sendLocal(t, f.ctx, f.r, append(prefix, build(limit)...), f.payer, signers...)
	after, err := f.client.GetPool(f.ctx, f.pool)
	if err != nil {
		t.Fatal(err)
	}
	spent := inputBefore - f.balance(t, in)
	received := f.balance(t, out) - outputBefore
	referral := f.balance(t, ref) - referralBefore
	trading := after.Metrics.TotalTradingBaseFee - before.Metrics.TotalTradingBaseFee + after.Metrics.TotalTradingQuoteFee - before.Metrics.TotalTradingQuoteFee
	protocol := after.Metrics.TotalProtocolBaseFee - before.Metrics.TotalProtocolBaseFee + after.Metrics.TotalProtocolQuoteFee - before.Metrics.TotalProtocolQuoteFee
	if spent != q.AmountIn || received != q.AmountOut || referral != q.ReferralFee || trading != q.TradingFee || protocol != q.ProtocolFee || after.SqrtPrice.BigInt().Cmp(q.NextSqrtPrice.BigInt()) != 0 {
		t.Fatalf("direction %d mode %d referral %t: got in %d out %d trading %d protocol %d referral %d price %s, quote %+v", p.Direction, p.Mode, p.HasReferral, spent, received, trading, protocol, referral, after.SqrtPrice.String(), q)
	}
	return q, sig
}

// TestSwapQuoteBundledLocalnet checks when a buy bundled with initialization receives the minimum fee.
func TestSwapQuoteBundledLocalnet(t *testing.T) {
	for _, schedule := range []struct {
		name                  string
		mode                  uint8
		reduction, minimumBps uint64
	}{
		{"linear", 0, 1_000_000, 80}, // 100 bps minus 10 bps twice
		{"exponential", 1, 1000, 81}, // 100 bps reduced by 10% twice
	} {
		for _, swap := range []struct {
			name string
			mode instructions.SwapMode
		}{
			{"exact_in", instructions.ExactIn},
			{"exact_out", instructions.ExactOut},
			{"partial_fill", instructions.PartialFill},
		} {
			for _, minimum := range []bool{false, true} {
				for _, ref := range []bool{false, true} {
					name := fmt.Sprintf("%s/%s/minimum%t/referral%t", schedule.name, swap.name, minimum, ref)
					t.Run(name, func(t *testing.T) {
						t.Parallel()
						cfg := testConfig()
						cfg.EnableFirstSwapWithMinFee = minimum
						cfg.PoolFees.BaseFee = dbc.BaseFeeParameters{
							CliffFeeNumerator: 10_000_000, BaseFeeMode: schedule.mode,
							FirstFactor: 2, SecondFactor: 100, ThirdFactor: schedule.reduction,
						}
						wantBps := uint64(100)
						if minimum && !ref {
							wantBps = schedule.minimumBps
						}
						newQuoteFixture(t).checkBundledBuy(t, cfg, swap.mode, ref, wantBps)
					})
				}
			}
		}
	}
}

func (f *quoteFixture) checkBundledBuy(t *testing.T, cfg dbc.ConfigParameters, mode instructions.SwapMode, ref bool, wantBps uint64) {
	t.Helper()
	key, mint, init := f.prepare(t, cfg)
	owner, recipient := f.payer.PublicKey(), solana.NewWallet().PublicKey()
	base := mint.PublicKey()
	f.base, _, _ = solana.FindAssociatedTokenAddress(owner, base)
	f.quote, _, _ = solana.FindAssociatedTokenAddress(owner, solana.WrappedSol)
	f.refQuote, _, _ = solana.FindAssociatedTokenAddress(recipient, solana.WrappedSol)
	sendLocal(t, f.ctx, f.r, []solana.Instruction{
		ata.NewCreateInstruction(owner, owner, solana.WrappedSol).Build(),
		ata.NewCreateInstruction(owner, recipient, solana.WrappedSol).Build(),
		system.NewTransferInstruction(60_000_000, owner, f.quote).Build(),
		token.NewSyncNativeInstruction(f.quote).Build(),
	}, f.payer)
	// No RPC pool exists yet. SwapBaseAmount is a conservative lower bound
	// on the initial base reserve for this variable-supply fixture.
	p := f.params(t, &common.Pool{Config: key, Creator: owner, BaseMint: base, BaseVault: helpers.DeriveTokenVaultPDA(f.pool, base),
		QuoteVault: helpers.DeriveTokenVaultPDA(f.pool, solana.WrappedSol), SqrtPrice: f.cfg.SqrtStartPrice, BaseReserve: f.cfg.SwapBaseAmount})
	p.Pool.ActivationPoint = p.CurrentSlot
	p.Mode, p.BundledInitialization, p.HasReferral, p.Amount = mode, true, ref, 50_000_000

	q, _ := f.execute(t, p, false, init, mint)
	// Quote-token fees round up on the actual input, which varies for exact-out.
	want := (q.AmountIn*wantBps + 9_999) / 10_000
	if got := q.TradingFee + q.ProtocolFee + q.ReferralFee; got != want {
		t.Fatalf("bundled fee = %d, want %d (%d bps on %d)", got, want, wantBps, q.AmountIn)
	}
}

// TestLegacyBundledBuyLocalnet checks the offline SPL builder with a first-buy discount.
func TestLegacyBundledBuyLocalnet(t *testing.T) {
	f := newQuoteFixture(t)
	f.legacy = true
	cfg := testConfig()
	cfg.PoolFees.BaseFee = dbc.BaseFeeParameters{CliffFeeNumerator: 10_000_000, FirstFactor: 2, SecondFactor: 100, ThirdFactor: 1_000_000}
	f.checkBundledBuy(t, cfg, instructions.ExactIn, false, 80)
}
