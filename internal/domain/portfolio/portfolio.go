// Package portfolio contains pure cost-basis, valuation and margin arithmetic.
package portfolio

import (
	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

// Buy applies a weighted-average cost basis. Fees are capitalized into the
// basis so holding P&L is net of entry costs. The policy is documented as a
// learning calculation, not a tax basis.
func Buy(qty, avgCost, addQty, price, fees decimal.Decimal) (newQty, newAvg decimal.Decimal) {
	if addQty.IsZero() {
		return qty, avgCost
	}
	oldBasis := qty.Mul(avgCost)
	addBasis := addQty.Mul(price).Add(fees)
	newQty = qty.Add(addQty)
	if newQty.IsZero() {
		return decimal.Zero, decimal.Zero
	}
	newAvg = oldBasis.Add(addBasis).Div(newQty)
	return newQty, newAvg
}

// Sell returns remaining quantity and realized P&L in the instrument currency.
// Realized P&L includes the exit fee, not the entry fee already in avgCost.
func Sell(qty, avgCost, sellQty, price, fees decimal.Decimal) (remaining, realized decimal.Decimal, err error) {
	if sellQty.IsNegative() || sellQty.GreaterThan(qty) {
		return qty, decimal.Zero, money.ErrInsufficientQuantity
	}
	remaining = qty.Sub(sellQty)
	realized = sellQty.Mul(price.Sub(avgCost)).Sub(fees)
	if remaining.IsZero() {
		return decimal.Zero, realized, nil
	}
	return remaining, realized, nil
}

// MarginLeg is an open margin position valued in JPY.
type MarginLeg struct {
	Side           string // LONG or SHORT
	Quantity       decimal.Decimal
	EntryPrice     decimal.Decimal
	CurrentPrice   decimal.Decimal
	FX             decimal.Decimal // JPY per instrument currency
	DepositJPY     decimal.Decimal
	AccruedFeesJPY decimal.Decimal
	Market         string
}

type MarginSummary struct {
	DepositJPY       decimal.Decimal
	UnrealizedJPY    decimal.Decimal
	AccruedFeesJPY   decimal.Decimal
	GrossExposureJPY decimal.Decimal
	EquityJPY        decimal.Decimal
	MaintenanceRatio decimal.Decimal
	HasPositions     bool
}

// MarginValue computes equity = deposits + unrealized - accrued fees. For a
// short, entry proceeds are not added to account assets because the current
// buy-back liability is netted in the unrealized term.
func MarginValue(legs []MarginLeg) MarginSummary {
	s := MarginSummary{DepositJPY: decimal.Zero, UnrealizedJPY: decimal.Zero, AccruedFeesJPY: decimal.Zero, GrossExposureJPY: decimal.Zero}
	for _, l := range legs {
		s.DepositJPY = s.DepositJPY.Add(l.DepositJPY)
		s.AccruedFeesJPY = s.AccruedFeesJPY.Add(l.AccruedFeesJPY)
		notional := l.CurrentPrice.Mul(l.Quantity).Mul(l.FX)
		s.GrossExposureJPY = s.GrossExposureJPY.Add(notional)
		var pnl decimal.Decimal
		if l.Side == "SHORT" {
			pnl = l.EntryPrice.Sub(l.CurrentPrice)
		} else {
			pnl = l.CurrentPrice.Sub(l.EntryPrice)
		}
		s.UnrealizedJPY = s.UnrealizedJPY.Add(pnl.Mul(l.Quantity).Mul(l.FX))
	}
	s.EquityJPY = s.DepositJPY.Add(s.UnrealizedJPY).Sub(s.AccruedFeesJPY)
	s.HasPositions = s.GrossExposureJPY.IsPositive()
	if s.HasPositions {
		s.MaintenanceRatio = s.EquityJPY.Div(s.GrossExposureJPY)
	}
	return s
}

// ApplyExternalFlow updates a time-weighted return chain. External flows are
// deposits, withdrawals and account transfers; trading P&L and fees are not
// flows. A non-positive base or pre-flow equity cannot produce a meaningful
// percentage, so the base resets without introducing a fake return.
func ApplyExternalFlow(cumulativeFactor, baseEquity, equityBefore, flow, equityAfter decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	if baseEquity.IsPositive() && equityBefore.IsPositive() {
		cumulativeFactor = cumulativeFactor.Mul(equityBefore.Div(baseEquity))
	}
	if equityAfter.IsPositive() {
		return cumulativeFactor, equityAfter
	}
	return cumulativeFactor, decimal.Zero
}

// ReturnFactor returns the current all-time factor if the chain is valid.
func ReturnFactor(cumulativeFactor, baseEquity, currentEquity decimal.Decimal) (decimal.Decimal, bool) {
	if !baseEquity.IsPositive() || !currentEquity.IsPositive() {
		return decimal.Zero, false
	}
	return cumulativeFactor.Mul(currentEquity.Div(baseEquity)), true
}

// Percent returns a return percentage with four decimal places.
func Percent(factor decimal.Decimal, ok bool) (decimal.Decimal, bool) {
	if !ok {
		return decimal.Zero, false
	}
	return factor.Sub(decimal.NewFromInt(1)).Mul(decimal.NewFromInt(100)).Round(4), true
}
