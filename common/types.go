// Package common holds DBC program addresses, limits and account type aliases.
package common

import dbc "github.com/MeteoraAg/dbc-go/generated"

// Rounding specifies how to round fractional token amounts.
type Rounding int

const (
	// Up rounds toward the next whole unit.
	Up Rounding = iota
	// Down discards the fraction.
	Down
)

// BaseFeeConfig stores the starting fee and the parameters for its schedule or rate limiter.
type BaseFeeConfig = dbc.BaseFeeConfig

// DynamicFeeConfig controls how volatility changes the swap fee.
type DynamicFeeConfig = dbc.DynamicFeeConfig

// PoolFeesConfig groups the base and dynamic fee settings for a pool.
type PoolFeesConfig = dbc.PoolFeesConfig

// LiquidityDistributionConfig pairs a range’s upper square-root price with its liquidity.
type LiquidityDistributionConfig = dbc.LiquidityDistributionConfig

// LockedVestingConfig defines when locked base tokens become available and how much each period releases.
type LockedVestingConfig = dbc.LockedVestingConfig

// PoolConfig holds the curve, fee rules and migration settings shared by pools.
type PoolConfig = dbc.PoolConfig

// VolatilityTracker records the pool’s volatility accumulator and reference values for dynamic fees.
type VolatilityTracker = dbc.VolatilityTracker

// PoolMetrics tracks cumulative protocol and trading fees separately for each mint.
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
