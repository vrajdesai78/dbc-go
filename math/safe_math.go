// Package math provides the exact integer arithmetic behind DBC quotes and fees.
package math

import (
	"errors"
	"math/big"

	"github.com/MeteoraAg/dbc-go/common"
)

// Add returns a + b in a new integer.
func Add(a, b *big.Int) *big.Int {
	return new(big.Int).Add(a, b)
}

// Sub returns a - b, or an error if b exceeds a.
func Sub(a, b *big.Int) (*big.Int, error) {
	if b.Cmp(a) > 0 {
		return nil, errors.New("SafeMath: subtraction overflow")
	}
	return new(big.Int).Sub(a, b), nil
}

// Mul returns the product of a and b in a new integer.
func Mul(a, b *big.Int) *big.Int {
	return new(big.Int).Mul(a, b)
}

// Div returns the Euclidean quotient of a and b, or an error if b is zero.
func Div(a, b *big.Int) (*big.Int, error) {
	if b.Sign() == 0 {
		return nil, errors.New("SafeMath: division by zero")
	}
	return new(big.Int).Div(a, b), nil
}

// Mod returns the nonnegative remainder of a divided by b, or an error if b is zero.
func Mod(a, b *big.Int) (*big.Int, error) {
	if b.Sign() == 0 {
		return nil, errors.New("SafeMath: modulo by zero")
	}
	return new(big.Int).Mod(a, b), nil
}

// Shl returns a shifted left by b bits without modifying a.
func Shl(a *big.Int, b uint) *big.Int {
	return new(big.Int).Lsh(a, b)
}

// Shr returns a shifted right by b bits without modifying a.
func Shr(a *big.Int, b uint) *big.Int {
	return new(big.Int).Rsh(a, b)
}

// Pow raises a Q64.64 base to an integer exponent by repeated squaring.
// Set scaling to retain Q64.64 precision or clear it to discard the fractional bits.
// The zero-exponent and unit-base shortcuts always return Q64.64 one.
func Pow(base, exponent *big.Int, scaling bool) (*big.Int, error) {
	one := new(big.Int).Lsh(big.NewInt(1), uint(common.Resolution))

	if exponent.Sign() == 0 {
		return new(big.Int).Set(one), nil
	}
	if base.Sign() == 0 {
		return big.NewInt(0), nil
	}
	if base.Cmp(one) == 0 {
		return new(big.Int).Set(one), nil
	}

	isNegative := exponent.Sign() < 0
	absExponent := new(big.Int)
	if isNegative {
		absExponent.Neg(exponent)
	} else {
		absExponent.Set(exponent)
	}

	result := new(big.Int).Set(one)
	currentBase := new(big.Int).Set(base)
	exp := new(big.Int).Set(absExponent)

	for exp.Sign() != 0 {
		if exp.Bit(0) == 1 {
			mulResult := Mul(result, currentBase)
			divResult, err := Div(mulResult, one)
			if err != nil {
				return nil, err
			}
			result = divResult
		}
		mulResult := Mul(currentBase, currentBase)
		divResult, err := Div(mulResult, one)
		if err != nil {
			return nil, err
		}
		currentBase = divResult
		exp.Rsh(exp, 1)
	}

	if isNegative {
		oneSquared := Mul(one, one)
		divResult, err := Div(oneSquared, result)
		if err != nil {
			return nil, err
		}
		result = divResult
	}

	if scaling {
		return result, nil
	}

	divResult, err := Div(result, one)
	if err != nil {
		return nil, err
	}
	return divResult, nil
}
