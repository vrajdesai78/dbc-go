package math

import (
	"math/big"

	"github.com/MeteoraAg/dbc-go/common"
)

// GetDeltaAmountQuoteUnsigned computes the quote amount for a liquidity range.
// Formula: Δb = L (√P_upper - √P_lower)
func GetDeltaAmountQuoteUnsigned(
	lowerSqrtPrice *big.Int,
	upperSqrtPrice *big.Int,
	liquidity *big.Int,
	round common.Rounding,
) (*big.Int, error) {
	if liquidity.Sign() == 0 {
		return big.NewInt(0), nil
	}

	// delta sqrt price: (√P_upper - √P_lower)
	deltaSqrtPrice, err := Sub(upperSqrtPrice, lowerSqrtPrice)
	if err != nil {
		return nil, err
	}

	// L * (√P_upper - √P_lower)
	prod := Mul(liquidity, deltaSqrtPrice)

	if round == common.Up {
		denominator := new(big.Int).Lsh(big.NewInt(1), uint(common.Resolution*2))

		// ceiling division: (a + b - 1) / b
		denominatorMinusOne, err := Sub(denominator, big.NewInt(1))
		if err != nil {
			return nil, err
		}
		numerator := Add(prod, denominatorMinusOne)
		return Div(numerator, denominator)
	} else { // common.Down
		return Shr(prod, uint(common.Resolution*2)), nil
	}
}

// GetQuoteReserveFromNextSqrtPrice sums quote amounts across the curve up to the given price.
func GetQuoteReserveFromNextSqrtPrice(nextSqrtPrice *big.Int, config *common.PoolConfig) (*big.Int, error) {
	totalAmount := big.NewInt(0)

	for i := range config.Curve {
		var lowerSqrtPrice *big.Int
		if i == 0 {
			lowerSqrtPrice = config.SqrtStartPrice.BigInt()
		} else {
			lowerSqrtPrice = config.Curve[i-1].SqrtPrice.BigInt()
		}

		if nextSqrtPrice.Cmp(lowerSqrtPrice) > 0 {
			curveUpperSqrtPrice := config.Curve[i].SqrtPrice.BigInt()

			var upperSqrtPrice *big.Int
			if nextSqrtPrice.Cmp(curveUpperSqrtPrice) < 0 {
				upperSqrtPrice = nextSqrtPrice
			} else {
				upperSqrtPrice = curveUpperSqrtPrice
			}

			liquidity := config.Curve[i].Liquidity.BigInt()

			maxAmountIn, err := GetDeltaAmountQuoteUnsigned(
				lowerSqrtPrice,
				upperSqrtPrice,
				liquidity,
				common.Up,
			)
			if err != nil {
				return nil, err
			}

			totalAmount.Add(totalAmount, maxAmountIn)
		}
	}

	return totalAmount, nil
}
