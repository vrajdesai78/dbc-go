package math

import (
	"errors"
	"fmt"
	"math/bits"

	"github.com/MeteoraAg/dbc-go/common"
)

// ErrMathOverflow indicates a fee amount cannot fit in a uint64.
var ErrMathOverflow = errors.New("math overflow")

// SwapFees holds the three non-overlapping shares of a swap fee in token base units.
type SwapFees struct {
	TradingFee  uint64
	ProtocolFee uint64
	ReferralFee uint64
}

// SplitFees distributes an already calculated fee using PoolFeesConfig::split_fees.
// The referral is deducted from the protocol share. Both divisions round down.
func SplitFees(total uint64, hasReferral bool) SwapFees {
	protocol := percentOf(total, common.ProtocolFeePercent)
	fees := SwapFees{TradingFee: total - protocol, ProtocolFee: protocol}
	if hasReferral {
		fees.ReferralFee = percentOf(protocol, common.HostFeePercent)
		fees.ProtocolFee -= fees.ReferralFee
	}
	return fees
}

// A percentage up to 100 guarantees the quotient fits even for a full uint64 amount.
func percentOf(amount, percent uint64) uint64 {
	hi, lo := bits.Mul64(amount, percent)
	share, _ := bits.Div64(hi, lo, 100)
	return share
}

// ExcludeFee returns the net amount and fee shares for a fee-inclusive amount.
// numerator is scaled by common.FeeDenominator. Callers cap the final swap rate at
// common.MaxFeeNumerator, as the program does.
func ExcludeFee(gross, numerator uint64, hasReferral bool) (uint64, SwapFees, error) {
	if numerator > common.FeeDenominator {
		return 0, SwapFees{}, errors.New("swap fee exceeds 100%")
	}
	total, err := mulDivCeil(gross, numerator, common.FeeDenominator)
	if err != nil {
		return 0, SwapFees{}, err
	}
	return gross - total, SplitFees(total, hasReferral), nil
}

// IncludeFee returns the gross amount needed to deliver net and the resulting fee shares.
// numerator uses the same scale as ExcludeFee.
func IncludeFee(net, numerator uint64, hasReferral bool) (uint64, SwapFees, error) {
	if numerator > common.FeeDenominator {
		return 0, SwapFees{}, errors.New("swap fee exceeds 100%")
	}
	gross, err := mulDivCeil(net, common.FeeDenominator, common.FeeDenominator-numerator)
	if err != nil {
		return 0, SwapFees{}, err
	}
	return gross, SplitFees(gross-net, hasReferral), nil
}

// Rust uses a u128 product. Div64 requires a nonzero divisor greater than hi.
func mulDivCeil(x, y, divisor uint64) (uint64, error) {
	hi, lo := bits.Mul64(x, y)
	if hi >= divisor {
		return 0, fmt.Errorf("%w: fee calculation overflows uint64", ErrMathOverflow)
	}
	q, r := bits.Div64(hi, lo, divisor)
	if r != 0 {
		if q == ^uint64(0) {
			return 0, fmt.Errorf("%w: rounded fee calculation overflows uint64", ErrMathOverflow)
		}
		q++
	}
	return q, nil
}
