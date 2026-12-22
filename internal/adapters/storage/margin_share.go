package storage

import "github.com/shopspring/decimal"

// MarginShare is the part of a position that goes with some of its shares. The
// close, its estimate, the transfer and its preview all divide a position here.
type MarginShare struct {
	DepositJPY, InterestJPY, BorrowJPY, TransferredJPY decimal.Decimal
}

func (m MarginShare) AccruedJPY() decimal.Decimal { return m.InterestJPY.Add(m.BorrowJPY) }

// EquityJPY is what the shares are worth with the given gain, in whole yen.
func (m MarginShare) EquityJPY(pnlJPY decimal.Decimal) decimal.Decimal {
	return m.DepositJPY.Add(pnlJPY).Sub(m.AccruedJPY()).Round(0)
}

func (p MarginPosition) Share(qty decimal.Decimal) MarginShare {
	if p.Quantity.IsZero() {
		return MarginShare{}
	}
	of := func(v decimal.Decimal) decimal.Decimal { return v.Mul(qty).Div(p.Quantity) }
	return MarginShare{DepositJPY: of(p.DepositJPY), InterestJPY: of(p.AccruedInterestJPY), BorrowJPY: of(p.AccruedBorrowJPY), TransferredJPY: of(p.TransferredValueJPY)}
}

// PNL is the result in the instrument's currency of closing qty at price.
func (p MarginPosition) PNL(price, qty decimal.Decimal) decimal.Decimal {
	if p.Side == "SHORT" {
		return p.EntryPrice.Sub(price).Mul(qty)
	}
	return price.Sub(p.EntryPrice).Mul(qty)
}
