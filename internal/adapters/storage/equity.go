package storage

import (
	"context"
	"database/sql"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

// AccountEquity is an account's total assets in JPY.
type AccountEquity struct {
	JPY decimal.Decimal
	// Known is false when the account holds dollars and no USD/JPY rate exists
	// yet. JPY then covers only the yen part and must not decide anything.
	Known bool
}

// EquityTx computes total account assets in JPY: cash + spot market value +
// margin equity. Missing quotes fall back to cost basis.
func (s *Store) EquityTx(ctx context.Context, tx *sql.Tx, accountID string) (AccountEquity, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return AccountEquity{}, err
	}
	total := decimal.Zero
	known := true
	add := func(ccy string, native decimal.Decimal) {
		if ccy == string(money.USD) {
			known = known && (fxKnown || native.IsZero())
			native = native.Mul(fx)
		}
		total = total.Add(native)
	}
	rows, err := tx.QueryContext(ctx, `SELECT currency,amount FROM cash_balances WHERE account_id=?`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy string
		var amt decColumn
		if err := rows.Scan(&ccy, &amt); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		add(ccy, dec(amt))
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT h.currency,h.quantity,COALESCE(q.price,''),h.avg_cost FROM holdings h
		LEFT JOIN quotes q ON q.instrument_id=h.instrument_id WHERE h.account_id=? AND h.quantity<>'0'`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy string
		var price, avg, qty decColumn
		if err := rows.Scan(&ccy, &qty, &price, &avg); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(avg)
		}
		add(ccy, dec(qty).Mul(p))
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT p.currency,p.side,p.quantity,p.entry_price,p.deposit_jpy,p.accrued_interest_jpy,p.accrued_borrow_jpy,
		COALESCE(q.price,'') FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
		WHERE p.account_id=? AND p.status='OPEN'`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy, side string
		var price, dep, ai, ab, qty, entry decColumn
		if err := rows.Scan(&ccy, &side, &qty, &entry, &dep, &ai, &ab, &price); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		eq := dec(dep).Sub(dec(ai)).Sub(dec(ab))
		d := dec(qty).Mul(p.Sub(dec(entry)))
		if side == "SHORT" {
			d = dec(qty).Mul(dec(entry).Sub(p))
		}
		add(ccy, d)
		total = total.Add(eq)
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	return AccountEquity{JPY: total.Round(0), Known: known}, nil
}

func (s *Store) Equity(ctx context.Context, accountID string) (AccountEquity, error) {
	var out AccountEquity
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		out, e = s.EquityTx(ctx, tx, accountID)
		return e
	})
	return out, err
}

// valuationFXTx returns the USD/JPY rate for valuing an account, and false when
// none is known yet. Callers decide what an unknown rate means for them: a
// stand-in such as 1 would turn dollars into yen. Postings use FXRateTx.
func (s *Store) valuationFXTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, bool, error) {
	rate, _, err := s.latestFX(ctx, tx)
	if FXUnavailable(err) {
		return decimal.Zero, false, nil
	}
	return rate, err == nil, err
}
