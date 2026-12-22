package instructions_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go/sysvar"
)

// TestTypeScriptQuotes replays swapQuote2 from SDK a13081c on the README
// Devnet pool at slot 534265452. It also runs in a separate consumer module.
func TestTypeScriptQuotes(t *testing.T) {
	var fixture struct {
		Pool, Config, Clock []byte
		Quotes              []struct {
			Mode                                                             instructions.SwapMode
			Direction                                                        instructions.TradeDirection
			Referral                                                         bool
			Amount, Input, Output, Minimum, Maximum, Trading, Protocol, Host uint64
			Price                                                            string
		}
	}
	raw, err := os.ReadFile("testdata/typescript-quotes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	pool, err := helpers.DeserializePool(fixture.Pool)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := helpers.DeserializePoolConfig(fixture.Config)
	if err != nil {
		t.Fatal(err)
	}
	clock, err := sysvar.DecodeClock(fixture.Clock)
	if err != nil {
		t.Fatal(err)
	}
	if clock.Slot != 534265452 || len(fixture.Quotes) != 12 {
		t.Fatal("incomplete Devnet fixture")
	}
	client, err := instructions.NewDbcClient("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	p := instructions.SwapQuoteParams{Pool: pool, Config: cfg, CurrentSlot: clock.Slot, CurrentTimestamp: uint64(clock.UnixTimestamp), SlippageBps: 50}
	for _, v := range fixture.Quotes {
		p.Mode, p.Direction, p.HasReferral, p.Amount = v.Mode, v.Direction, v.Referral, v.Amount
		q, err := client.SwapQuote(p)
		if err != nil || q.AmountIn != v.Input || q.AmountOut != v.Output || q.MinimumAmountOut != v.Minimum || q.MaximumAmountIn != v.Maximum || q.TradingFee != v.Trading || q.ProtocolFee != v.Protocol || q.ReferralFee != v.Host || q.NextSqrtPrice.String() != v.Price {
			t.Errorf("got %+v, %v, want %+v", q, err, v)
		}
	}
	// A flat fee must still respect activation, including exact-output sells.
	for _, activation := range []uint8{0, 1} {
		cfg.ActivationType = activation
		pool.ActivationPoint = p.CurrentSlot + 1
		if activation == 1 {
			pool.ActivationPoint = p.CurrentTimestamp + 1
		}
		if _, err := client.SwapQuote(p); !errors.Is(err, instructions.ErrPoolNotActive) {
			t.Fatalf("activation %d: %v", activation, err)
		}
	}
}
