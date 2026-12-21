package instructions

import (
	"errors"

	m "github.com/MeteoraAg/dbc-go/math"
)

// Use errors.Is to classify quote and swap failures without parsing their text.
var (
	ErrPoolNotActive         = errors.New("pool has not activated")
	ErrPoolCompleted         = errors.New("bonding curve is complete")
	ErrMathOverflow          = m.ErrMathOverflow
	ErrInsufficientLiquidity = errors.New("insufficient liquidity")
	ErrExceededInputAmount   = errors.New("swap exceeds input limit")
	ErrInvalidParams         = errors.New("invalid swap parameters")
	ErrPoolConfigMismatch    = errors.New("pool and config do not match")
	ErrUnsupported           = errors.New("unsupported swap configuration")
)
