package instructions

import (
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	m "github.com/MeteoraAg/dbc-go/math"
	bin "github.com/gagliardetto/binary"
)

// SwapMode matches the on-chain swap2 discriminants.
type SwapMode uint8

const (
	// ExactIn spends the whole input amount or fails.
	ExactIn SwapMode = iota
	// PartialFill spends up to the input amount, stopping at the migration price.
	PartialFill
	// ExactOut receives the requested output amount or fails.
	ExactOut
)

// TradeDirection is relative to the pool's base mint.
type TradeDirection uint8

const (
	// Buy spends quote tokens for base tokens.
	Buy TradeDirection = iota
	// Sell spends base tokens for quote tokens.
	Sell
)

// SwapQuoteParams contains a matching pair of account snapshots and the chain clock.
// Amount is the requested output for ExactOut and the input budget otherwise.
// Use token base units, Unix seconds for CurrentTimestamp and basis points for
// SlippageBps (100 means 1%). Set HasReferral when the swap pays a referral account.
type SwapQuoteParams struct {
	Pool                          *common.Pool
	Config                        *common.PoolConfig
	CurrentSlot, CurrentTimestamp uint64
	Direction                     TradeDirection
	Mode                          SwapMode
	Amount                        uint64
	SlippageBps                   uint16
	HasReferral                   bool
	// Set only for a top-level swap after initializing this same pool
	// in the same transaction, with the instructions sysvar supplied.
	BundledInitialization bool
	// Required for a Token-2022 quote mint. Supply its active epoch fee, or
	// an explicit zero value when the mint has no transfer fee extension.
	QuoteTransferFee *TransferFee
}

// SwapQuoteResult reports expected wallet amounts in token base units.
// Only ExactOut sets MaximumAmountIn. Other modes set MinimumAmountOut.
// Fee shares use the input mint when FeeOnInput is true, otherwise the output mint.
type SwapQuoteResult struct {
	AmountIn, AmountOut               uint64
	MinimumAmountOut, MaximumAmountIn uint64
	NextSqrtPrice                     bin.Uint128
	FeeOnInput                        bool
	// Amounts withheld by Token-2022 on the main transfers, separate from DBC fees.
	BaseTransferFee, QuoteTransferFee uint64
	m.SwapFees
}

// SwapQuote computes a swap without RPC calls or changes to the supplied snapshots.
func (c *DbcClient) SwapQuote(p SwapQuoteParams) (SwapQuoteResult, error) {
	q, err := p.quote()
	if err != nil {
		return SwapQuoteResult{}, fmt.Errorf("quote direction %d mode %d amount %d: %w", p.Direction, p.Mode, p.Amount, err)
	}
	return q, nil
}

func (p SwapQuoteParams) quote() (SwapQuoteResult, error) {
	cfg, pool := p.Config, p.Pool
	switch {
	case cfg == nil || pool == nil:
		return SwapQuoteResult{}, fmt.Errorf("%w: pool and config are required", ErrInvalidParams)
	case p.Amount == 0 || p.SlippageBps > basisPoints:
		return SwapQuoteResult{}, fmt.Errorf("%w: invalid swap amount or slippage", ErrInvalidParams)
	case p.Direction > Sell || p.Mode > ExactOut:
		return SwapQuoteResult{}, fmt.Errorf("%w: unsupported swap direction or mode", ErrUnsupported)
	case cfg.ActivationType > activationByTimestamp || cfg.CollectFeeMode > collectOutputToken || cfg.EnableFirstSwapWithMinFee > 1:
		return SwapQuoteResult{}, fmt.Errorf("%w: unsupported pool configuration", ErrUnsupported)
	case cfg.TransferFeeFlag > 1 || cfg.TokenType > tokenProgram2022 || cfg.QuoteTokenFlag > tokenProgram2022:
		return SwapQuoteResult{}, fmt.Errorf("%w: invalid token flags", ErrInvalidParams)
	case pool.IsMigrated != 0 || pool.QuoteReserve >= cfg.MigrationQuoteThreshold:
		return SwapQuoteResult{}, ErrPoolCompleted
	}
	// The base fee is fixed before migration. The quote mint can change
	// fees by epoch, so an offline quote needs an explicit snapshot.
	var base, quote TransferFee
	if cfg.TransferFeeFlag != 0 {
		if cfg.TokenType != tokenProgram2022 || cfg.TransferFeeBasisPoints > 1000 {
			return SwapQuoteResult{}, fmt.Errorf("%w: invalid base transfer fee", ErrInvalidParams)
		}
		base = TransferFee{MaximumFee: ^uint64(0), BasisPoints: cfg.TransferFeeBasisPoints}
	}
	if (cfg.QuoteTokenFlag == tokenProgram2022) != (p.QuoteTransferFee != nil) {
		return SwapQuoteResult{}, fmt.Errorf("%w: supply an active quote transfer fee only for Token-2022 quote mints", ErrInvalidParams)
	}
	if p.QuoteTransferFee != nil {
		quote = *p.QuoteTransferFee
		if quote.BasisPoints > 10000 {
			return SwapQuoteResult{}, fmt.Errorf("%w: invalid quote transfer fee", ErrInvalidParams)
		}
	}
	in, out := quote, base
	if p.Direction == Sell {
		in, out = base, quote
	}
	// Apply transfer fees around the DBC calculation, before slippage.
	original := p.Amount
	var err error
	if p.Mode == ExactOut {
		p.Amount, err = out.gross(original)
	} else {
		p.Amount = in.net(original)
	}
	if err != nil {
		return SwapQuoteResult{}, err
	}
	if p.Amount == 0 {
		return SwapQuoteResult{}, fmt.Errorf("%w: transfer fee consumes input", ErrInvalidParams)
	}
	q, err := p.curveQuote()
	if err != nil {
		return SwapQuoteResult{}, err
	}
	gross := original
	if p.Mode == ExactOut || q.AmountIn < p.Amount {
		gross, err = in.gross(q.AmountIn)
		if err != nil {
			return SwapQuoteResult{}, err
		}
	}
	net := out.net(q.AmountOut)
	if net == 0 {
		return SwapQuoteResult{}, fmt.Errorf("%w: transfer fee consumes output", ErrInvalidParams)
	}
	q.QuoteTransferFee, q.BaseTransferFee = gross-q.AmountIn, q.AmountOut-net
	if p.Direction == Sell {
		q.QuoteTransferFee, q.BaseTransferFee = q.BaseTransferFee, q.QuoteTransferFee
	}
	q.AmountIn, q.AmountOut = gross, net
	if p.Mode == ExactOut {
		limit := quotient(m.Mul(integer(q.AmountIn), integer(basisPoints+uint64(p.SlippageBps))), integer(basisPoints), false)
		if !limit.IsUint64() {
			return SwapQuoteResult{}, fmt.Errorf("%w: maximum input overflows uint64", ErrMathOverflow)
		}
		q.MaximumAmountIn = limit.Uint64()
	} else {
		q.MinimumAmountOut = quotient(m.Mul(integer(q.AmountOut), integer(basisPoints-uint64(p.SlippageBps))), integer(basisPoints), false).Uint64()
	}
	return q, nil
}

func (p SwapQuoteParams) curveQuote() (SwapQuoteResult, error) {
	pool := p.Pool
	cfg := p.Config
	q := SwapQuoteResult{FeeOnInput: p.Direction == Buy && cfg.CollectFeeMode == collectQuoteToken}
	var curveIn, curveOut uint64
	var err error
	if p.Mode == ExactOut {
		q.AmountOut = p.Amount
		curveOut = p.Amount
		if !q.FeeOnInput {
			curveOut, q.SwapFees, err = p.includeFee(q.AmountOut)
			if err != nil {
				return SwapQuoteResult{}, err
			}
		}
		curveIn, _, q.NextSqrtPrice, err = p.walkCurve(curveOut)
		if err != nil {
			return SwapQuoteResult{}, err
		}
		q.AmountIn = curveIn
		if q.FeeOnInput {
			q.AmountIn, q.SwapFees, err = p.includeFee(curveIn)
			if err != nil {
				return SwapQuoteResult{}, err
			}
		}
	} else {
		rate, err := p.feeRate(p.Amount, false)
		if err != nil {
			return SwapQuoteResult{}, err
		}
		q.AmountIn = p.Amount
		curveIn = p.Amount
		if q.FeeOnInput {
			curveIn, q.SwapFees, err = m.ExcludeFee(p.Amount, rate, p.HasReferral)
			if err != nil {
				return SwapQuoteResult{}, err
			}
		}
		var left uint64
		curveOut, left, q.NextSqrtPrice, err = p.walkCurve(curveIn)
		if err != nil {
			return SwapQuoteResult{}, err
		}
		if left != 0 {
			curveIn -= left
			q.AmountIn = curveIn
			if q.FeeOnInput {
				q.AmountIn, q.SwapFees, err = p.includeFee(curveIn)
				if err != nil {
					return SwapQuoteResult{}, err
				}
				if q.AmountIn > p.Amount {
					return SwapQuoteResult{}, fmt.Errorf("%w: partial fill exceeds input budget", ErrExceededInputAmount)
				}
			}
		}
		q.AmountOut = curveOut
		if !q.FeeOnInput {
			q.AmountOut, q.SwapFees, err = m.ExcludeFee(curveOut, rate, p.HasReferral)
			if err != nil {
				return SwapQuoteResult{}, err
			}
		}
	}
	inputReserve, outputReserve := pool.QuoteReserve, pool.BaseReserve
	if p.Direction == Sell {
		inputReserve, outputReserve = outputReserve, inputReserve
	}
	if q.AmountOut == 0 {
		return SwapQuoteResult{}, fmt.Errorf("%w: amount too small, output rounds to zero", ErrInvalidParams)
	}
	if curveOut > outputReserve || curveIn > ^uint64(0)-inputReserve {
		return SwapQuoteResult{}, fmt.Errorf("%w: insufficient reserves", ErrInsufficientLiquidity)
	}
	return q, nil
}

func (p SwapQuoteParams) includeFee(net uint64) (uint64, m.SwapFees, error) {
	rate, err := p.feeRate(net, true)
	if err != nil {
		return 0, m.SwapFees{}, err
	}
	return m.IncludeFee(net, rate, p.HasReferral)
}

// TransferFee is a Token-2022 mint's active fee for the current epoch.
// MaximumFee is the cap in token base units. A zero cap disables fees.
type TransferFee struct {
	BasisPoints uint16
	MaximumFee  uint64
}

func (f TransferFee) net(gross uint64) uint64 {
	if f.BasisPoints == 0 || f.MaximumFee == 0 {
		return gross
	}
	fee := quotient(m.Mul(integer(gross), integer(uint64(f.BasisPoints))), integer(basisPoints), true)
	return gross - min(fee.Uint64(), f.MaximumFee)
}

// Invert the rounded-up fee, choosing the smallest gross amount that delivers net.
func (f TransferFee) gross(net uint64) (uint64, error) {
	if net == 0 || f.BasisPoints == 0 || f.MaximumFee == 0 {
		return net, nil
	}
	fee := f.MaximumFee
	if uint64(f.BasisPoints) < basisPoints {
		rate := uint64(f.BasisPoints)
		uncapped := quotient(m.Mul(integer(net), integer(rate)), integer(basisPoints-rate), true)
		if uncapped.IsUint64() {
			fee = min(fee, uncapped.Uint64())
		}
	}
	if fee > ^uint64(0)-net {
		return 0, fmt.Errorf("%w: transfer amount overflows uint64", ErrMathOverflow)
	}
	return net + fee, nil
}
