package instructions_test

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestSwapNativeLocalnet compares SOL balance changes with quotes and checks partial-fill refunds.
func TestSwapNativeLocalnet(t *testing.T) {
	f := newQuoteFixture(t)
	cfg := testConfig()
	cfg.MigrationQuoteThreshold = 100_000_000
	f.create(t, cfg)
	// A separate fee payer isolates the trader's SOL delta from network fees.
	fees := solana.NewWallet()
	owner := f.payer.PublicKey()
	sendLocal(t, f.ctx, f.r, []solana.Instruction{system.NewTransferInstruction(5_000_000, owner, fees.PublicKey()).Build()}, f.payer)
	lamports := func() uint64 {
		b, err := f.r.GetBalance(f.ctx, owner, rpc.CommitmentConfirmed)
		if err != nil {
			t.Fatal(err)
		}
		return b.Value
	}
	for _, bad := range []instructions.SwapParams{
		{Mode: instructions.ExactIn},
		{Mode: instructions.PartialFill, AmountIn: 10, MaxIn: 12},
		{Mode: instructions.ExactOut, AmountOut: 10},
		{Mode: instructions.ExactOut, AmountOut: 10, MaxIn: 12, MinOut: 1},
		{Mode: instructions.SwapMode(3), AmountIn: 1},
		{Direction: instructions.TradeDirection(2), AmountIn: 1},
	} {
		bad.Pool, bad.Payer = f.pool, owner
		if _, err := f.client.Swap(f.ctx, bad); err == nil {
			t.Fatalf("accepted invalid swap %+v", bad)
		}
	}
	wrapped := f.balance(t, f.quote)
	for _, tc := range []struct {
		name      string
		direction instructions.TradeDirection
		mode      instructions.SwapMode
		amount    uint64
	}{
		{"buy", instructions.Buy, instructions.ExactIn, 50_000_000},
		{"sell", instructions.Sell, instructions.ExactIn, 2_000_000},
		{"buy exact output", instructions.Buy, instructions.ExactOut, 10_000_000},
		{"partial buy", instructions.Buy, instructions.PartialFill, 150_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f.snapshot(t)
			p.Direction, p.Mode, p.Amount = tc.direction, tc.mode, tc.amount
			q, err := f.client.SwapQuote(p)
			if err != nil {
				t.Fatal(err)
			}
			s := instructions.SwapParams{Pool: f.pool, Payer: owner, Direction: p.Direction, Mode: p.Mode}
			if p.Mode == instructions.ExactOut {
				s.AmountOut, s.MaxIn = p.Amount, q.MaximumAmountIn
			} else {
				s.AmountIn, s.MinOut = p.Amount, q.MinimumAmountOut
			}
			ixs, err := f.client.Swap(f.ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := f.client.GetSwapSnapshot(f.ctx, f.pool)
			if err != nil || snapshot.Slot() == 0 {
				t.Fatalf("snapshot: %v", err)
			}
			request := instructions.QuoteRequest{Direction: p.Direction, Mode: p.Mode, Amount: p.Amount, SlippageBps: p.SlippageBps}
			got, err := snapshot.Quote(request)
			if err != nil || got != q {
				t.Fatalf("snapshot quote %+v, want %+v: %v", got, q, err)
			}
			wrong := s
			wrong.Config = owner
			if _, err := f.client.SwapFromSnapshot(f.ctx, snapshot, wrong); !errors.Is(err, instructions.ErrPoolConfigMismatch) {
				t.Fatalf("config mismatch: %v", err)
			}
			built, err := f.client.SwapFromSnapshot(f.ctx, snapshot, s)
			if err != nil || !reflect.DeepEqual(ixs, built) {
				t.Fatalf("snapshot swap differs: %v", err)
			}
			if p.Mode == instructions.ExactOut {
				rent, err := f.r.GetMinimumBalanceForRentExemption(f.ctx, 165, rpc.CommitmentConfirmed)
				if err != nil {
					t.Fatal(err)
				}
				data, err := ixs[1].Data()
				if err != nil || len(data) != 12 || binary.LittleEndian.Uint64(data[4:]) != rent+q.MaximumAmountIn {
					t.Fatal("incorrect exact-out SOL funding")
				}
			}
			beforeSOL, beforeBase := lamports(), f.balance(t, f.base)
			sendLocal(t, f.ctx, f.r, built, fees, f.payer)
			if repeated, err := snapshot.Quote(request); err != nil || repeated != q {
				t.Fatal("snapshot changed after trading")
			}
			afterSOL, afterBase := lamports(), f.balance(t, f.base)
			spent, received := beforeSOL-afterSOL, afterBase-beforeBase
			if p.Direction == instructions.Sell {
				spent, received = beforeBase-afterBase, afterSOL-beforeSOL
			}
			after := f.snapshot(t).Pool
			if spent != q.AmountIn || received != q.AmountOut || after.SqrtPrice.BigInt().Cmp(q.NextSqrtPrice.BigInt()) != 0 ||
				after.Metrics.TotalTradingQuoteFee-p.Pool.Metrics.TotalTradingQuoteFee != q.TradingFee ||
				after.Metrics.TotalProtocolQuoteFee-p.Pool.Metrics.TotalProtocolQuoteFee != q.ProtocolFee || q.ReferralFee != 0 {
				t.Fatalf("SOL swap spent %d received %d, quote %+v", spent, received, q)
			}
			if p.Mode == instructions.PartialFill && spent >= p.Amount {
				t.Fatal("expected unused SOL refund")
			}
			if f.balance(t, f.quote) != wrapped {
				t.Fatal("existing WSOL account changed")
			}
		})
	}
}

func (f *quoteFixture) createToken2022Pool(t *testing.T) solana.PublicKey {
	return f.tokenPool(t, nil)
}
func (f *quoteFixture) tokenPool(t *testing.T, fee *dbc.TransferFeeParameters) solana.PublicKey {
	t.Helper()
	owner := f.payer.PublicKey()
	key, mint := solana.NewWallet(), solana.NewWallet()
	base, config := mint.PublicKey(), key.PublicKey()
	cfg := testConfig()
	cfg.TokenType = 1
	if fee != nil {
		cfg.TokenSupply = &dbc.TokenSupplyParams{PreMigrationTokenSupply: 100_000_000_000, PostMigrationTokenSupply: 100_000_000_000}
		cfg.MigrationFeeOption = 6
		cfg.MigratedPoolFee = dbc.MigratedPoolFee{CollectFeeMode: 2, PoolFeeBps: 100}
		cfg.CompoundingFeeBps = 5000
	}
	ix, err := f.client.CreateConfig(f.ctx, instructions.CreateConfigParams{
		Config: config, Payer: owner, FeeClaimer: owner, LeftoverReceiver: owner, QuoteMint: solana.WrappedSol, ConfigParameters: cfg, TransferFeeParameters: fee,
	})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, f.ctx, f.r, []solana.Instruction{ix}, f.payer, key)
	f.cfg, err = f.client.GetPoolConfig(f.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	f.pool = helpers.DeriveDbcPoolPDA(solana.WrappedSol, base, config)
	init, err := f.client.CreatePool(f.ctx, instructions.CreatePoolParams{Config: config, PoolCreator: owner, Payer: owner, BaseMint: base, Name: "Swap test", Symbol: "S22"})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, f.ctx, f.r, init, f.payer, mint)
	return base
}

// TestSwapToken2022BaseLocalnet compares both trade directions across all modes for a Token-2022 base mint.
func TestSwapToken2022BaseLocalnet(t *testing.T) {
	testTokenSwaps(t, nil)
}

// TestTransferFeeLocalnet checks wallet deltas after the base mint withholds a transfer fee.
func TestTransferFeeLocalnet(t *testing.T) {
	testTokenSwaps(t, &dbc.TransferFeeParameters{TransferFeeBasisPoints: 137, WithheldAuthority: 1, MigratedTransferFeeAuthorityOption: 3})
}
func testTokenSwaps(t *testing.T, fee *dbc.TransferFeeParameters) {
	f := newQuoteFixture(t)
	owner := f.payer.PublicKey()
	base := f.tokenPool(t, fee)
	var err error
	f.base, _, err = solana.FindAssociatedTokenAddressWithProgram(owner, base, solana.Token2022ProgramID)
	if err != nil {
		t.Fatal(err)
	}
	f.quote, _, err = solana.FindAssociatedTokenAddress(owner, solana.WrappedSol)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, f.ctx, f.r, []solana.Instruction{
		ata.NewCreateInstruction(owner, owner, solana.WrappedSol).Build(),
		ata.NewCreateInstructionWithTokenProgram(owner, owner, base, solana.Token2022ProgramID).Build(),
		system.NewTransferInstruction(200_000_000, owner, f.quote).Build(),
		token.NewSyncNativeInstruction(f.quote).Build(),
	}, f.payer)
	if fee == nil {
		legacy := *f
		legacy.legacy = true
		buy := legacy.snapshot(t)
		buy.Amount = 1_000_000
		legacy.trade(t, buy, false)
	}
	for mode := instructions.ExactIn; mode <= instructions.ExactOut; mode++ {
		for direction := instructions.Buy; direction <= instructions.Sell; direction++ {
			p := f.snapshot(t)
			p.Direction, p.Mode, p.Amount = direction, mode, 40_000_000
			if direction == instructions.Sell {
				p.Amount = 2_000_000
			}
			snapshot, err := f.client.GetSwapSnapshot(f.ctx, f.pool)
			if err != nil {
				t.Fatal(err)
			}
			got, err := snapshot.Quote(instructions.QuoteRequest{Amount: p.Amount, Mode: p.Mode, Direction: p.Direction, SlippageBps: p.SlippageBps})
			if err != nil {
				t.Fatal(err)
			}
			q := f.trade(t, p, false)
			if got != q {
				t.Fatal("Token-2022 snapshot differs from executed trade")
			}
			if fee != nil && q.BaseTransferFee == 0 {
				t.Fatal("no transfer fee")
			}
		}
	}
}
