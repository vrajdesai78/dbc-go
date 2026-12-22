package instructions

import (
	"fmt"
	"math/big"

	"github.com/MeteoraAg/dbc-go/common"
	m "github.com/MeteoraAg/dbc-go/math"
	bin "github.com/gagliardetto/binary"
)

func integer(n uint64) *big.Int { return new(big.Int).SetUint64(n) }

// All curve quantities are nonnegative. Round inputs up and outputs down.
func quotient(n, d *big.Int, up bool) *big.Int {
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(n, d, r)
	if up && r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// Both price and liquidity are Q64.64. For base, the two scale factors
// cancel against the price product. For quote, divide by 2^128.
func rangeDelta(p, q, l *big.Int, base, input bool) *big.Int {
	diff := new(big.Int).Sub(q, p)
	product := m.Mul(l, diff.Abs(diff))
	if base {
		return quotient(product, m.Mul(p, q), input)
	}
	return quotient(product, m.Shl(big.NewInt(1), 128), input)
}

func nextPrice(p, l, a *big.Int, base, buy bool) (*big.Int, error) {
	if !base {
		delta := quotient(m.Shl(a, 128), l, !buy)
		if buy {
			return m.Add(p, delta), nil
		}
		return m.Sub(p, delta)
	}
	// A buy removes base from the curve. A sell adds it.
	ap := m.Mul(a, p)
	if buy {
		ap.Neg(ap)
	}
	d := m.Add(l, ap)
	if d.Sign() <= 0 {
		return nil, fmt.Errorf("%w: insufficient base liquidity", ErrInsufficientLiquidity)
	}
	return quotient(m.Mul(p, l), d, true), nil
}

// walkCurve returns the opposite token amount and any unfilled specified amount.
// Exact-out specifies output, while exact-in and partial-fill specify input.
func (p SwapQuoteParams) walkCurve(amount uint64) (other, left uint64, price bin.Uint128, err error) {
	cfg := p.Config
	buy, exactOut := p.Direction == Buy, p.Mode == ExactOut
	specifiedBase := buy == exactOut
	current, start, stop := p.Pool.SqrtPrice.BigInt(), cfg.SqrtStartPrice.BigInt(), cfg.MigrationSqrtPrice.BigInt()
	if start.Sign() == 0 || current.Cmp(start) < 0 || current.Cmp(stop) > 0 {
		return 0, 0, price, fmt.Errorf("%w: invalid pool price", ErrInvalidParams)
	}
	remaining, total := integer(amount), new(big.Int)
	for j := range cfg.Curve {
		i := j
		if !buy {
			i = len(cfg.Curve) - 1 - j
		}
		point := cfg.Curve[i]
		upper, l := point.SqrtPrice.BigInt(), point.Liquidity.BigInt()
		if upper.Sign() == 0 && l.Sign() == 0 {
			continue
		}
		lower := start
		if i > 0 {
			lower = cfg.Curve[i-1].SqrtPrice.BigInt()
		}
		if l.Sign() == 0 || lower.Sign() == 0 || upper.Cmp(lower) <= 0 {
			return 0, 0, price, fmt.Errorf("%w: invalid liquidity range", ErrInvalidParams)
		}
		target := lower
		if buy {
			target = upper
			if !exactOut && target.Cmp(stop) > 0 {
				target = stop
			}
			if target.Cmp(current) <= 0 {
				continue
			}
		} else if target.Cmp(current) >= 0 {
			continue
		}
		capacity := rangeDelta(current, target, l, specifiedBase, !exactOut)
		next := target
		// Rust solves the last sell range directly, even at exact capacity.
		if remaining.Cmp(capacity) < 0 || (!buy && i == 0 && (!exactOut || remaining.Cmp(capacity) == 0)) {
			next, err = nextPrice(current, l, remaining, specifiedBase, buy)
			if err != nil {
				return 0, 0, price, err
			}
			if !buy && next.Cmp(start) < 0 {
				next = start
				remaining.Sub(remaining, capacity)
			} else {
				remaining.SetUint64(0)
			}
		} else {
			remaining.Sub(remaining, capacity)
		}
		total.Add(total, rangeDelta(current, next, l, !specifiedBase, exactOut))
		current = next
		if remaining.Sign() == 0 || (buy && current.Cmp(stop) >= 0) {
			break
		}
	}
	if !total.IsUint64() || !remaining.IsUint64() {
		return 0, 0, price, ErrMathOverflow
	}
	if current.Cmp(stop) > 0 || (remaining.Sign() != 0 && p.Mode != PartialFill) {
		return 0, 0, price, fmt.Errorf("%w: swap exceeds available liquidity", ErrInsufficientLiquidity)
	}
	return total.Uint64(), remaining.Uint64(), bin.Uint128{Lo: current.Uint64(), Hi: m.Shr(current, common.Resolution).Uint64()}, nil
}
