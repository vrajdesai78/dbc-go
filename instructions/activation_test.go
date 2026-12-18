package instructions_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestSwapActivationLocalnet checks pre-activation rejection and fee changes under both chain clocks.
// DBC activates new pools immediately. Move only the activation point in
// copies of program-created pools and let a fresh validator's clock advance.
func TestSwapActivationLocalnet(t *testing.T) {
	program := os.Getenv("DBC_ACTIVATION_PROGRAM")
	if program == "" {
		t.Skip("set DBC_ACTIVATION_PROGRAM to the local DBC binary")
	}
	dir := t.TempDir()
	fixtures := make(map[string]*quoteFixture)
	for activation, clock := range []string{"slot", "timestamp"} {
		for mode, schedule := range []string{"linear", "exponential"} {
			f := newQuoteFixture(t)
			cfg := testConfig()
			cfg.EnableFirstSwapWithMinFee = false
			cfg.ActivationType = uint8(activation)
			cfg.PoolFees.BaseFee = dbc.BaseFeeParameters{
				BaseFeeMode: uint8(mode), CliffFeeNumerator: 10_000_000, FirstFactor: 2,
				SecondFactor: []uint64{10, 4}[activation], ThirdFactor: []uint64{1_000_000, 1000}[mode],
			}
			key, mint, init := f.prepare(t, cfg)
			sendLocal(t, f.ctx, f.r, init, f.payer, mint)
			fixtures[clock+"/"+schedule] = f
			t.Logf("%s/%s config=%s pool=%s", clock, schedule, key, f.pool)
		}
	}
	// Set a common timestamp only after all source transactions have landed.
	start := uint64(time.Now().Unix() + 15)
	for _, f := range fixtures {
		pool := f.snapshot(t).Pool
		pool.ActivationPoint = 36
		if f.cfg.ActivationType == 1 {
			pool.ActivationPoint = start
		}
		f.exportPool(t, dir, pool)
	}
	endpoint := seededValidator(t, program, dir)
	for name, source := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, client, r, payer := localnetAt(t, endpoint)
			f := &quoteFixture{ctx: ctx, client: client, r: r, payer: payer, pool: source.pool}
			pool, err := client.GetPool(ctx, f.pool)
			if err != nil {
				t.Fatal(err)
			}
			f.cfg, err = client.GetPoolConfig(ctx, pool.Config)
			if err != nil {
				t.Fatal(err)
			}
			f.fund(t, pool.BaseMint)
			f.checkBeforeActivation(t)
			// First rate, one reduction, and a full period past the second (last) reduction.
			for _, period := range []uint64{0, 1, 3} {
				f.waitPeriod(t, period)
				for _, mode := range []instructions.SwapMode{instructions.ExactIn, instructions.ExactOut, instructions.PartialFill} {
					p := f.snapshot(t)
					p.Mode, p.Amount = mode, 10_000_000+period
					if mode == instructions.ExactOut {
						p.Direction, p.Amount = instructions.Sell, 1_000_000+period
					}
					q, sig := f.execute(t, p, false, nil)
					tx := f.transaction(t, sig)
					// DBC emits its exact Clock::unix_timestamp. RPC blockTime is an estimate.
					timestamp := swapTimestamp(t, tx)
					point := tx.Slot
					if f.cfg.ActivationType == 1 {
						point = timestamp
					}
					fee := f.cfg.PoolFees.BaseFee
					if point < pool.ActivationPoint {
						t.Fatal("successful swap before activation")
					}
					actual := (point - pool.ActivationPoint) / fee.SecondFactor
					if actual < period || (period < 2 && actual != period) {
						t.Fatalf("wanted period %d, executed in %d at point %d", period, actual, point)
					}
					// Requote the same pre-trade state at the precise execution clock.
					p.CurrentSlot, p.CurrentTimestamp = tx.Slot, timestamp
					executed, err := client.SwapQuote(p)
					if err != nil || executed != q {
						t.Fatalf("execution quote %+v, initial %+v, err %v", executed, q, err)
					}
					t.Logf("activation=%d period=%d mode=%d slot=%d timestamp=%d in=%d out=%d fees=%d", pool.ActivationPoint, actual, mode, tx.Slot, timestamp, q.AmountIn, q.AmountOut, q.TradingFee+q.ProtocolFee)
				}
			}
		})
	}
}

func (f *quoteFixture) transaction(t *testing.T, sig solana.Signature) *rpc.GetTransactionResult {
	t.Helper()
	for {
		tx, err := f.r.GetTransaction(f.ctx, sig, &rpc.GetTransactionOpts{Commitment: rpc.CommitmentConfirmed, Encoding: solana.EncodingBase64})
		if errors.Is(err, rpc.ErrNotFound) && f.ctx.Err() == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if tx.Meta == nil || tx.BlockTime == nil {
			t.Fatalf("missing transaction metadata for %s", sig)
		}
		return tx
	}
}

func swapTimestamp(t *testing.T, tx *rpc.GetTransactionResult) uint64 {
	t.Helper()
	// Anchor's 8-byte CPI prefix precedes the IDL EvtSwap3 discriminator.
	// current_timestamp is the event's final u64.
	tag := []byte{187, 119, 248, 13, 175, 255, 64, 63}
	for _, group := range tx.Meta.InnerInstructions {
		for _, ix := range group.Instructions {
			data := ix.Data
			if len(data) >= 24 && bytes.Equal(data[8:16], tag) {
				return binary.LittleEndian.Uint64(data[len(data)-8:])
			}
		}
	}
	t.Fatal("missing DBC EvtSwap3")
	return 0
}

func (f *quoteFixture) checkBeforeActivation(t *testing.T) {
	t.Helper()
	before := f.snapshot(t)
	quote, base := f.balance(t, f.quote), f.balance(t, f.base)
	for _, mode := range []instructions.SwapMode{instructions.ExactIn, instructions.ExactOut, instructions.PartialFill} {
		p := f.snapshot(t)
		p.Mode, p.Amount = mode, 1_000_000
		if _, err := f.client.SwapQuote(p); err == nil || !strings.Contains(err.Error(), "not activated") {
			t.Fatalf("expected inactive quote, got %v", err)
		}
		s := instructions.SwapParams{Pool: f.pool, Payer: f.payer.PublicKey(), Mode: mode, KeepWrappedSOL: true}
		if mode == instructions.ExactOut {
			s.AmountOut, s.MaxIn = p.Amount, 2_000_000
		} else {
			s.AmountIn = p.Amount
		}
		ixs, err := f.client.Swap(f.ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		signed := signedLocal(t, f.ctx, f.r, ixs, f.payer)
		// Send through the validator so the failed transaction has a recorded slot.
		sig, err := f.r.SendTransactionWithOpts(f.ctx, signed, rpc.TransactionOpts{SkipPreflight: true, PreflightCommitment: rpc.CommitmentConfirmed})
		if err != nil {
			t.Fatal(err)
		}
		tx := f.transaction(t, sig)
		// Rust computes elapsed time using checked subtraction.
		if tx.Meta.Err == nil || !strings.Contains(strings.Join(tx.Meta.LogMessages, " "), "MathOverflow") {
			t.Fatalf("expected MathOverflow, got %v: %v", tx.Meta.Err, tx.Meta.LogMessages)
		}
		t.Logf("rejected before activation=%d mode=%d slot=%d blockTime=%d signature=%s", p.Pool.ActivationPoint, mode, tx.Slot, *tx.BlockTime, sig)
	}
	after := f.snapshot(t)
	point := after.CurrentSlot
	if f.cfg.ActivationType == 1 {
		point = after.CurrentTimestamp
	}
	if point >= after.Pool.ActivationPoint {
		t.Fatal("missed pre-activation window")
	}
	if *before.Pool != *after.Pool || f.balance(t, f.quote) != quote || f.balance(t, f.base) != base {
		t.Fatal("failed swaps changed pool or token balances")
	}
}
