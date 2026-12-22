package instructions_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/MeteoraAg/dbc-go/instructions"
)

// TestValidatorQuotes replays measured wallet deltas, fee counters and final
// prices from the a13081c DBC binary. Only fields used in pricing are retained.
func TestValidatorQuotes(t *testing.T) {
	var vectors []struct {
		Name                                       string
		Params                                     instructions.SwapQuoteParams
		Input, Output, Trading, Protocol, Referral uint64
		Price                                      string
	}
	raw, err := os.ReadFile("testdata/validator-quotes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 13 {
		t.Fatalf("expected 13 program quotes, got %d", len(vectors))
	}
	client, err := instructions.NewDbcClient("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			q, err := client.SwapQuote(v.Params)
			if err != nil {
				t.Fatal(err)
			}
			if q.AmountIn != v.Input || q.AmountOut != v.Output || q.TradingFee != v.Trading || q.ProtocolFee != v.Protocol || q.ReferralFee != v.Referral || q.NextSqrtPrice.String() != v.Price {
				t.Fatalf("quote %+v, expected in %d out %d trading %d protocol %d referral %d price %s", q, v.Input, v.Output, v.Trading, v.Protocol, v.Referral, v.Price)
			}
		})
	}
}
