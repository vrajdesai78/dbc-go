package common

import dbc "github.com/MeteoraAg/dbc-go/generated"

// Rounding specifies how to round fractional token amounts.
type Rounding int

const (
	Up Rounding = iota
	Down
)

// BaseFeeConfig aliases the generated BaseFeeConfig type.
type BaseFeeConfig = dbc.BaseFeeConfig

// DynamicFeeConfig aliases the generated DynamicFeeConfig type.
type DynamicFeeConfig = dbc.DynamicFeeConfig

// PoolFeesConfig aliases the generated PoolFeesConfig type.
type PoolFeesConfig = dbc.PoolFeesConfig

// LiquidityDistributionConfig aliases the generated LiquidityDistributionConfig type.
type LiquidityDistributionConfig = dbc.LiquidityDistributionConfig

// LockedVestingConfig aliases the generated LockedVestingConfig type.
type LockedVestingConfig = dbc.LockedVestingConfig

// PoolConfig aliases the generated PoolConfig type.
type PoolConfig = dbc.PoolConfig

// VolatilityTracker aliases the generated VolatilityTracker type.
type VolatilityTracker = dbc.VolatilityTracker

// PoolMetrics aliases the generated PoolMetrics type.
type PoolMetrics = dbc.PoolMetrics

// Pool exposes the state inside a VirtualPool account without its discriminator.
type Pool = dbc.PoolState

// PoolFeeMetrics summarizes unclaimed fees and cumulative trading fees.
type PoolFeeMetrics struct {
	Current struct {
		PartnerBaseFee  uint64
		PartnerQuoteFee uint64
		CreatorBaseFee  uint64
		CreatorQuoteFee uint64
	}
	Total struct {
		TotalTradingBaseFee  uint64
		TotalTradingQuoteFee uint64
	}
}
