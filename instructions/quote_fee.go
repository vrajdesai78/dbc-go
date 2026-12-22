package instructions

import (
	"fmt"
	"math/big"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	m "github.com/MeteoraAg/dbc-go/math"
)

const basisPoints = 10_000

func (p SwapQuoteParams) feeRate(amount uint64, net bool) (uint64, error) {
	point := p.CurrentSlot
	if p.Config.ActivationType == activationByTimestamp {
		point = p.CurrentTimestamp
	}
	if point < p.Pool.ActivationPoint {
		return 0, ErrPoolNotActive
	}
	elapsed := point - p.Pool.ActivationPoint
	minimum := p.BundledInitialization && p.Config.EnableFirstSwapWithMinFee == 1 && p.Pool.HasSwap == 0 && !p.HasReferral
	f := p.Config.PoolFees.BaseFee
	if f.CliffFeeNumerator > common.MaxFeeNumerator {
		return 0, fmt.Errorf("%w: invalid starting fee", ErrInvalidParams)
	}
	var rate uint64
	var err error
	switch f.BaseFeeMode {
	case feeSchedulerLinear, feeSchedulerExponential:
		rate, err = scheduledFee(f, elapsed, minimum)
	case feeRateLimiter:
		rate = f.CliffFeeNumerator
		disabled := f.FirstFactor == 0 && f.SecondFactor == 0 && f.ThirdFactor == 0
		if p.Config.CollectFeeMode != collectQuoteToken || (!disabled && (f.FirstFactor == 0 || f.FirstFactor >= basisPoints || f.SecondFactor == 0 || f.ThirdFactor == 0)) {
			return 0, fmt.Errorf("%w: invalid rate limiter", ErrInvalidParams)
		}
		if !minimum && !disabled && p.Direction == Buy && elapsed <= f.SecondFactor {
			limiter := rateLimiter{cliff: rate, step: uint64(f.FirstFactor) * (common.FeeDenominator / basisPoints), size: f.ThirdFactor}
			if net {
				rate, err = limiter.fromNet(amount)
			} else {
				rate = limiter.fromGross(amount)
			}
		}
	default:
		return 0, fmt.Errorf("%w: unsupported base fee mode", ErrUnsupported)
	}
	if err != nil {
		return 0, err
	}
	rate = min(rate, common.MaxFeeNumerator)
	dynamic := p.Config.PoolFees.DynamicFee
	if minimum || dynamic.Initialized == 0 {
		return rate, nil
	}

	// update_pre_swap changes the references for the next trade. This trade
	// still uses the accumulator stored in the supplied pool snapshot.
	v := m.Mul(p.Pool.VolatilityTracker.VolatilityAccumulator.BigInt(), integer(uint64(dynamic.BinStep)))
	square := m.Mul(v, v)
	scaled := m.Add(m.Mul(square, integer(uint64(dynamic.VariableFeeControl))), integer(99_999_999_999))
	if square.BitLen() > 128 || scaled.BitLen() > 128 {
		return 0, fmt.Errorf("%w: dynamic fee overflow", ErrMathOverflow)
	}
	extra := scaled.Quo(scaled, integer(100_000_000_000))
	if !extra.IsUint64() || extra.Uint64() >= common.MaxFeeNumerator-rate {
		return common.MaxFeeNumerator, nil
	}
	return rate + extra.Uint64(), nil
}

func scheduledFee(f dbc.BaseFeeConfig, elapsed uint64, minimum bool) (uint64, error) {
	periods := uint64(f.FirstFactor)
	if !minimum {
		if f.SecondFactor == 0 {
			return f.CliffFeeNumerator, nil
		}
		periods = min(periods, elapsed/f.SecondFactor)
	}
	if f.BaseFeeMode == feeSchedulerLinear {
		if periods != 0 && f.ThirdFactor > f.CliffFeeNumerator/periods {
			return 0, fmt.Errorf("%w: linear fee underflow", ErrMathOverflow)
		}
		return f.CliffFeeNumerator - periods*f.ThirdFactor, nil
	}
	if f.ThirdFactor >= basisPoints {
		return 0, fmt.Errorf("%w: invalid exponential reduction", ErrInvalidParams)
	}
	one := m.Shl(big.NewInt(1), common.Resolution)
	reduction := quotient(m.Mul(one, integer(f.ThirdFactor)), integer(basisPoints), false)
	factor, err := m.Pow(new(big.Int).Sub(one, reduction), integer(periods), true)
	if err != nil || factor.Sign() == 0 {
		return 0, fmt.Errorf("%w: exponential fee underflow", ErrMathOverflow)
	}
	return m.Shr(m.Mul(integer(f.CliffFeeNumerator), factor), common.Resolution).Uint64(), nil
}
