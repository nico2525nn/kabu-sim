package storage

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/portfolio"
	"kabu-sim/internal/domain/rules"
)

func (s *Store) AddCashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency, delta decimal.Decimal, kind, refID string) error {
	return s.addCashTx(ctx, tx, accountID, ccy, delta, kind, refID)
}

func (s *Store) CashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	return s.cashTx(ctx, tx, accountID, ccy)
}

// BuyHoldingTx increases a spot holding using weighted-average cost. Entry
// fees are capitalized in the average cost.
func (s *Store) BuyHoldingTx(ctx context.Context, tx *sql.Tx, accountID string, in Instrument, qty, price, feesNative decimal.Decimal, refID string) (string, decimal.Decimal, error) {
	now := s.now()
	var id string
	var existingQty, avg decColumn
	err := tx.QueryRowContext(ctx, `SELECT id,quantity,avg_cost FROM holdings WHERE account_id=? AND instrument_id=?`, accountID, in.ID).Scan(&id, &existingQty, &avg)
	if errors.Is(err, sql.ErrNoRows) {
		id = NewID("hld")
	} else if err != nil {
		return "", decimal.Zero, err
	}
	newQty, newAvg := portfolio.Buy(dec(existingQty), dec(avg), qty, price, feesNative)
	basis := newQty.Mul(newAvg)
	if _, err := tx.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,opened_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,instrument_id) DO UPDATE SET quantity=excluded.quantity,avg_cost=excluded.avg_cost,cost_basis_native=excluded.cost_basis_native,updated_at=excluded.updated_at`,
		id, accountID, in.ID, in.LocalSymbol, in.Name, in.Market, in.Currency, newQty.String(), newAvg.String(), basis.String(), fmtTime(now), fmtTime(now)); err != nil {
		return "", decimal.Zero, err
	}
	seq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return "", decimal.Zero, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,operation_seq,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("hmv"), accountID, id, in.ID, "BUY", qty.String(), price.String(), newAvg.String(), "order", refID, seq, fmtTime(now)); err != nil {
		return "", decimal.Zero, err
	}
	return id, newAvg, nil
}

// SellHoldingTx reduces a spot holding and returns realized native P&L. Full
// sells keep no zero-quantity row.
func (s *Store) SellHoldingTx(ctx context.Context, tx *sql.Tx, accountID string, in Instrument, qty, price, feesNative decimal.Decimal, refID string) (decimal.Decimal, error) {
	now := s.now()
	var id string
	var tq, existingQty, tv, avg decColumn
	err := tx.QueryRowContext(ctx, `SELECT id,quantity,avg_cost,transferred_quantity,transferred_value_jpy FROM holdings WHERE account_id=? AND instrument_id=?`, accountID, in.ID).Scan(&id, &existingQty, &avg, &tq, &tv)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, money.ErrInsufficientQuantity
	}
	if err != nil {
		return decimal.Zero, err
	}
	remaining, realized, err := portfolio.Sell(dec(existingQty), dec(avg), qty, price, feesNative)
	if err != nil {
		return decimal.Zero, err
	}
	remTQ, remTV := dec(tq), dec(tv)
	if remTQ.IsPositive() {
		soldTQ := remTQ.Mul(qty).Div(dec(existingQty))
		if soldTQ.GreaterThan(remTQ) {
			soldTQ = remTQ
		}
		remTQ = remTQ.Sub(soldTQ)
		if remTQ.IsZero() {
			remTV = decimal.Zero
		} else {
			remTV = dec(tv).Mul(remTQ).Div(remTQ.Add(soldTQ))
		}
	}
	if remaining.IsZero() {
		if _, err := tx.ExecContext(ctx, `DELETE FROM holdings WHERE id=?`, id); err != nil {
			return decimal.Zero, err
		}
	} else {
		basis := remaining.Mul(dec(avg))
		if _, err := tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,updated_at=? WHERE id=?`,
			remaining.String(), basis.String(), remTQ.String(), remTV.String(), fmtTime(now), id); err != nil {
			return decimal.Zero, err
		}
	}
	seq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return decimal.Zero, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,operation_seq,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("hmv"), accountID, id, in.ID, "SELL", qty.String(), price.String(), avg, "order", refID, seq, fmtTime(now)); err != nil {
		return decimal.Zero, err
	}
	return realized, nil
}

func (s *Store) CreateMarginPositionTx(ctx context.Context, tx *sql.Tx, p *MarginPosition, ruleProfile, ruleVersion string) error {
	if p.ID == "" {
		p.ID = NewID("mgn")
	}
	now := s.now()
	if p.OpenedAt.IsZero() {
		p.OpenedAt = now
	}
	if p.OriginalOpenedAt.IsZero() {
		p.OriginalOpenedAt = p.OpenedAt
	}
	p.Status = "OPEN"
	_, err := tx.ExecContext(ctx, `INSERT INTO margin_positions(id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
		accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,rule_profile,rule_version,origin_position_id,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at,
		interest_last_accrued_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'','','EXACT',?,?,?)`,
		p.ID, p.AccountID, p.InstrumentID, p.Symbol, p.Name, p.Market, p.Currency, p.Side, p.Quantity.String(), p.EntryPrice.String(), p.FXRateOpen.String(),
		p.DepositJPY.String(), p.AccruedInterestJPY.String(), p.AccruedBorrowJPY.String(), p.RealizedPNLJPY.String(), p.TransferredValueJPY.String(), p.TransferCount,
		p.Status, ruleProfile, ruleVersion, p.ID, fmtTime(p.OpenedAt), fmtTime(p.OriginalOpenedAt), nil)
	return err
}

func (s *Store) UpdateMarginPositionTx(ctx context.Context, tx *sql.Tx, p MarginPosition) error {
	_, err := tx.ExecContext(ctx, `UPDATE margin_positions SET account_id=?,quantity=?,entry_price=?,fx_rate_open=?,deposit_jpy=?,accrued_interest_jpy=?,
		accrued_borrow_jpy=?,realized_pnl_jpy=?,transferred_value_jpy=?,transfer_count=?,status=?,opened_at=?,original_opened_at=?,closed_at=?,close_price=?,close_fx=?,close_reason=?
		WHERE id=?`, p.AccountID, p.Quantity.String(), p.EntryPrice.String(), p.FXRateOpen.String(), p.DepositJPY.String(), p.AccruedInterestJPY.String(),
		p.AccruedBorrowJPY.String(), p.RealizedPNLJPY.String(), p.TransferredValueJPY.String(), p.TransferCount, p.Status, fmtTime(p.OpenedAt), fmtTime(p.OriginalOpenedAt),
		nullTimePtr(p.ClosedAt), nullStr(p.ClosePrice), nullStr(p.CloseFX), p.CloseReason, p.ID)
	return err
}

func nullStr(d decimal.Decimal) any {
	if d.IsZero() {
		return nil
	}
	return d.String()
}

// CloseMarginPositionTx records a full close. Partial closes are represented
// by reducing quantity and deposits first; this helper is for the final leg.
func (s *Store) CloseMarginPositionTx(ctx context.Context, tx *sql.Tx, p *MarginPosition, closePrice, closeFX, realizedJPY decimal.Decimal, reason string) error {
	now := s.now()
	p.Status = "CLOSED"
	p.ClosedAt = &now
	p.ClosePrice = closePrice
	p.CloseFX = closeFX
	p.RealizedPNLJPY = p.RealizedPNLJPY.Add(realizedJPY)
	p.CloseReason = reason
	return s.UpdateMarginPositionTx(ctx, tx, *p)
}

func (s *Store) marginAccrualFor(p MarginPosition, profile rules.RuleSet, last, at time.Time) (decimal.Decimal, decimal.Decimal, error) {
	if p.Status != "OPEN" || !p.Quantity.IsPositive() {
		return decimal.Zero, decimal.Zero, nil
	}
	if last.IsZero() {
		last = at
	}
	days := int(at.UTC().Truncate(24*time.Hour).Sub(last.UTC().Truncate(24*time.Hour)).Hours() / 24)
	if days <= 0 {
		return decimal.Zero, decimal.Zero, nil
	}
	terms := profile.ByMarket(rules.Market(marketOfCurrency(string(p.Currency)))).Margin
	rate := terms.BuyInterestAnnual
	interestSide := true
	if p.Side == "SHORT" {
		rate = terms.BorrowFeeAnnual
		interestSide = false
	}
	notional := p.Quantity.Mul(p.EntryPrice)
	jpy := notional.Mul(p.FXRateOpen).Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(int64(days)))
	if interestSide {
		return jpy, decimal.Zero, nil
	}
	return decimal.Zero, jpy, nil
}

// profileForRuleVersion falls back to the current rules only for a version that
// was never recorded; a failed read must not reprice the position.
func (s *Store) profileForRuleVersion(ctx context.Context, q querier, version string) (rules.RuleSet, error) {
	if version == "" {
		return s.Rules, nil
	}
	p, err := ruleProfile(ctx, q, version)
	if errors.Is(err, ErrNotFound) {
		slog.Warn("rule profile not recorded, using current rules", "version", version)
		return s.Rules, nil
	}
	return p, err
}

// ProjectMarginAccrual returns the unbooked calendar-day financing cost at the
// boundary without mutating the position. It uses the same versioned rules/FX/
// day policy as maintenance and close/transfer settlement.
func (s *Store) ProjectMarginAccrual(ctx context.Context, positionID string, at time.Time) (decimal.Decimal, decimal.Decimal, error) {
	p, err := s.MarginPosition(ctx, positionID)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	var last timeColumn
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(interest_last_accrued_at,opened_at) FROM margin_positions WHERE id=?`, positionID).Scan(&last); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	profile, err := s.profileForRuleVersion(ctx, s.DB, p.RuleVersion)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	return s.marginAccrualFor(p, profile, parseTime(last), at)
}

func (s *Store) accrueMarginPositionAsOfTx(ctx context.Context, tx *sql.Tx, positionID string, at time.Time) (MarginPosition, bool, error) {
	p, err := s.MarginPositionTx(ctx, tx, positionID)
	if err != nil {
		return MarginPosition{}, false, err
	}
	if p.Status != "OPEN" {
		return p, false, nil
	}
	var last timeColumn
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(interest_last_accrued_at,opened_at) FROM margin_positions WHERE id=?`, positionID).Scan(&last); err != nil {
		return MarginPosition{}, false, err
	}
	profile, err := s.profileForRuleVersion(ctx, tx, p.RuleVersion)
	if err != nil {
		return MarginPosition{}, false, err
	}
	interest, borrow, err := s.marginAccrualFor(p, profile, parseTime(last), at)
	if err != nil || (interest.IsZero() && borrow.IsZero()) {
		return p, false, err
	}
	p.AccruedInterestJPY = p.AccruedInterestJPY.Add(interest)
	p.AccruedBorrowJPY = p.AccruedBorrowJPY.Add(borrow)
	if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET accrued_interest_jpy=?, accrued_borrow_jpy=?, interest_last_accrued_at=? WHERE id=?`,
		p.AccruedInterestJPY.String(), p.AccruedBorrowJPY.String(), fmtTime(at), positionID); err != nil {
		return MarginPosition{}, false, err
	}
	seq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return MarginPosition{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO margin_accrual_events(id,position_id,account_id,interest_jpy,borrow_jpy,operation_seq,accrued_at) VALUES(?,?,?,?,?,?,?)`,
		NewID("mac"), positionID, p.AccountID, interest.String(), borrow.String(), seq, fmtTime(at)); err != nil {
		return MarginPosition{}, false, err
	}
	return p, true, nil
}

// AccrueMarginPositionAsOfTx settles unbooked calendar-day costs inside the
// caller's transaction, before the position is closed or transferred.
func (s *Store) AccrueMarginPositionAsOfTx(ctx context.Context, tx *sql.Tx, positionID string, at time.Time) (MarginPosition, error) {
	position, _, err := s.accrueMarginPositionAsOfTx(ctx, tx, positionID, at)
	return position, err
}

func (s *Store) accrueMarginAccountAsOfTx(ctx context.Context, tx *sql.Tx, accountID string, at time.Time) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM margin_positions WHERE account_id=? AND status='OPEN'`, accountID)
	if err != nil {
		return false, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	changed := false
	for _, id := range ids {
		_, accrued, err := s.accrueMarginPositionAsOfTx(ctx, tx, id, at)
		if err != nil {
			return false, err
		}
		changed = changed || accrued
	}
	return changed, nil
}

func (s *Store) AccrueMarginPositions(ctx context.Context, accountID string, now time.Time) error {
	_, err := s.AccrueMarginPositionsChanged(ctx, accountID, now)
	return err
}

func (s *Store) AccrueMarginPositionsChanged(ctx context.Context, accountID string, now time.Time) (bool, error) {
	var changed bool
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		changed, err = s.accrueMarginAccountAsOfTx(ctx, tx, accountID, now)
		return err
	})
	return err == nil && changed, err
}

func marketOfCurrency(ccy string) string {
	if ccy == "JPY" {
		return "JP"
	}
	return "US"
}
