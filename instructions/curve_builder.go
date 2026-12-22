package instructions

import (
	"errors"
	"math/big"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	m "github.com/MeteoraAg/dbc-go/math"
	bin "github.com/gagliardetto/binary"
)

// BuildCurve sets a fixed supply and a single DAMM v2 price range on a copy of cfg.
// Supply is in base units, migrationBps is the target share reserved for migration,
// and cfg.MigrationQuoteThreshold is in quote units. Locked vesting is unsupported.
func BuildCurve(cfg dbc.ConfigParameters, supply uint64, migrationBps uint16) (dbc.ConfigParameters, error) {
	if supply == 0 || migrationBps == 0 || migrationBps >= 10000 || cfg.MigrationQuoteThreshold == 0 || cfg.MigrationFee.FeePercentage >= 100 {
		return cfg, errors.New("invalid supply, migration share, threshold or fee")
	}
	// Price = net migration quote / target migration base. Keep the fraction
	// until the square root, avoiding a rounded intermediate token amount.
	net := m.Mul(integer(cfg.MigrationQuoteThreshold), integer(100-uint64(cfg.MigrationFee.FeePercentage)))
	price := sqrtRatio(m.Mul(net, integer(100)), m.Mul(integer(supply), integer(uint64(migrationBps))))
	return singleRange(cfg, supply, price)
}

// BuildCurveWithMarketCap sets the threshold and fixed-supply DAMM v2 curve.
// Both caps are in the smallest quote units and supply is in the smallest base units.
func BuildCurveWithMarketCap(cfg dbc.ConfigParameters, supply, initialCap, migrationCap uint64) (dbc.ConfigParameters, error) {
	if supply == 0 || initialCap == 0 || initialCap >= migrationCap || cfg.MigrationFee.FeePercentage >= 100 {
		return cfg, errors.New("expected positive supply, increasing caps and fee below 100%")
	}
	// Q = migrationCap / (sqrt(migrationCap/initialCap) + 1 - fee).
	// Find floor(Q) exactly: (100*M - q*(100-fee))²*I >= (100*q)²*M.
	lo, hi := uint64(0), migrationCap
	for hi-lo > 1 {
		q := lo + (hi-lo)/2
		left := new(big.Int).Sub(m.Mul(integer(100), integer(migrationCap)), m.Mul(integer(q), integer(100-uint64(cfg.MigrationFee.FeePercentage))))
		right := m.Mul(integer(100), integer(q))
		if m.Mul(m.Mul(left, left), integer(initialCap)).Cmp(m.Mul(m.Mul(right, right), integer(migrationCap))) >= 0 {
			lo = q
		} else {
			hi = q
		}
	}
	if lo == 0 {
		return cfg, errors.New("market caps yield zero migration threshold")
	}
	cfg.MigrationQuoteThreshold = lo
	return singleRange(cfg, supply, sqrtRatio(integer(migrationCap), integer(supply)))
}

func sqrtRatio(n, d *big.Int) *big.Int {
	return new(big.Int).Sqrt(quotient(m.Shl(n, 128), d, false))
}

func as128(x *big.Int) bin.Uint128 { return bin.Uint128{Lo: x.Uint64(), Hi: m.Shr(x, 64).Uint64()} }

func singleRange(cfg dbc.ConfigParameters, supply uint64, end *big.Int) (dbc.ConfigParameters, error) {
	if cfg.MigrationOption != migrateToDammV2 || cfg.LockedVesting != (dbc.LockedVestingParams{}) {
		return cfg, errors.New("curve builder requires DAMM v2 without locked vesting")
	}
	minPrice := integer(4295048016)
	maxPrice, _ := new(big.Int).SetString("79226673521066979257578248091", 10)
	if end.Cmp(minPrice) <= 0 || end.Cmp(maxPrice) >= 0 {
		return cfg, errors.New("migration price outside DBC bounds")
	}
	threshold := integer(cfg.MigrationQuoteThreshold)
	net := quotient(m.Mul(threshold, integer(100-uint64(cfg.MigrationFee.FeePercentage))), integer(100), true)
	// DAMM v2 uses full-range concentrated liquidity unless fees compound.
	var reserve *big.Int
	if cfg.MigratedPoolFee.CollectFeeMode == collectCompounding {
		reserve = quotient(m.Shl(net, 128), m.Mul(end, end), true)
	} else {
		liquidity := quotient(m.Shl(net, 128), new(big.Int).Sub(end, minPrice), false)
		if liquidity.BitLen() > 128 {
			return cfg, errors.New("migration liquidity exceeds u128")
		}
		reserve = rangeDelta(end, maxPrice, liquidity, true, true)
	}
	available := new(big.Int).Sub(integer(supply), reserve)
	if available.Sign() <= 0 || reserve.Sign() == 0 {
		return cfg, errors.New("insufficient base supply for swaps and migration")
	}
	// Eliminate liquidity from the two range deltas to solve for the starting price.
	scaled := m.Shl(threshold, 128)
	start := quotient(scaled, m.Mul(available, end), false)
	if start.Cmp(minPrice) < 0 || start.Cmp(end) >= 0 {
		return cfg, errors.New("starting price outside the tradable range")
	}
	width := new(big.Int).Sub(end, start)
	liquidity := quotient(scaled, width, false)
	fromBase := quotient(m.Mul(available, m.Mul(start, end)), width, false)
	if fromBase.Cmp(liquidity) < 0 {
		liquidity = fromBase
	}
	if liquidity.Sign() == 0 || liquidity.BitLen() > 128 || rangeDelta(start, end, liquidity, false, true).Cmp(threshold) != 0 {
		return cfg, errors.New("range cannot hold the migration threshold at this precision")
	}
	cfg.SqrtStartPrice = as128(start)
	cfg.Curve = []dbc.LiquidityDistributionParameters{{SqrtPrice: as128(end), Liquidity: as128(liquidity)}}
	cfg.TokenSupply = &dbc.TokenSupplyParams{PreMigrationTokenSupply: supply, PostMigrationTokenSupply: supply}
	return cfg, nil
}
