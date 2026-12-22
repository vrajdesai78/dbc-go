package instructions

import (
	"fmt"
	"math/big"

	"github.com/MeteoraAg/dbc-go/common"
	m "github.com/MeteoraAg/dbc-go/math"
)

// Legacy pools charge an increasing rate per reference-sized block of a buy.
type rateLimiter struct{ cliff, step, size uint64 }

func (r rateLimiter) blocks() uint64 { return (common.MaxFeeNumerator-r.cliff)/r.step + 1 }

func (r rateLimiter) fromGross(gross uint64) uint64 {
	if gross <= r.size {
		return r.cliff
	}
	// At most 9901 blocks before saturation (minimum step is 1 bps).
	n := min(gross/r.size, r.blocks())
	sum := n*r.cliff + r.step*n*(n-1)/2
	last := min(r.cliff+n*r.step, common.MaxFeeNumerator)
	weighted := m.Add(m.Mul(integer(sum), integer(r.size)), m.Mul(integer(last), integer(gross-n*r.size)))
	// Rust rounds twice, first to token units, then back to a rate.
	fee := quotient(weighted, integer(common.FeeDenominator), true)
	return quotient(m.Mul(fee, integer(common.FeeDenominator)), integer(gross), true).Uint64()
}

func (r rateLimiter) net(gross uint64) (uint64, error) {
	amount, _, err := m.ExcludeFee(gross, r.fromGross(gross), false)
	return amount, err
}

// fromNet mirrors the program's inverse for exact-out and partial fills.
// Solve the quadratic for complete blocks, then gross up the residual.
func (r rateLimiter) fromNet(net uint64) (uint64, error) {
	first, err := r.net(r.size)
	if err != nil || net <= first {
		return r.cliff, err
	}
	limit := m.Mul(integer(r.blocks()), integer(r.size))
	gross := ^uint64(0)
	if limit.IsUint64() {
		gross = limit.Uint64()
	}
	covered, err := r.net(gross)
	if err != nil {
		return 0, err
	}
	if net == covered {
		return r.fromGross(gross), nil
	}
	rate := uint64(common.MaxFeeNumerator)
	if net < covered {
		y := m.Mul(integer(2*common.FeeDenominator+r.step-2*r.cliff), integer(r.size))
		z := m.Mul(m.Mul(integer(2*common.FeeDenominator), integer(net)), integer(r.size))
		disc, err := m.Sub(m.Mul(y, y), m.Mul(integer(4*r.step), z))
		if err != nil {
			return 0, err
		}
		root := new(big.Int).Sub(y, new(big.Int).Sqrt(disc))
		estimate := quotient(root, integer(2*r.step), false)
		if !estimate.IsUint64() {
			return 0, fmt.Errorf("%w: rate limiter input overflow", ErrMathOverflow)
		}
		gross = estimate.Uint64()
		covered, err = r.net(gross)
		if err != nil || covered > net {
			return 0, fmt.Errorf("%w: invalid rate limiter estimate", ErrInvalidParams)
		}
		rate = r.cliff + r.step*(gross/r.size)
	}
	rest, _, err := m.IncludeFee(net-covered, rate, false)
	if err != nil || rest > ^uint64(0)-gross {
		return 0, fmt.Errorf("%w: rate limiter input overflow", ErrMathOverflow)
	}
	gross += rest
	effective := quotient(m.Mul(integer(gross-net), integer(common.FeeDenominator)), integer(gross), true).Uint64()
	if effective < r.cliff {
		return 0, fmt.Errorf("%w: rate limiter below starting fee", ErrInvalidParams)
	}
	return effective, nil
}
