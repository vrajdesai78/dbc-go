package instructions

import (
	"testing"

	"github.com/MeteoraAg/dbc-go/common"
	m "github.com/MeteoraAg/dbc-go/math"
)

// TestRateLimiterSmallReference checks that rounding a tiny block above 99% does
// not reject the trade. The program caps only the final rate.
func TestRateLimiterSmallReference(t *testing.T) {
	limiter := rateLimiter{cliff: 974_703_195, step: 7_500_000, size: 10}
	rate, err := limiter.fromNet(158_225_242)
	if err != nil {
		t.Fatal(err)
	}
	// Expected gross input comes from the Rust get_swap_result_from_exact_output.
	gross, _, err := m.IncludeFee(158_225_242, min(rate, common.MaxFeeNumerator), false)
	if err != nil || gross != 15_822_524_200 {
		t.Fatalf("gross %d at rate %d, %v", gross, rate, err)
	}
}
