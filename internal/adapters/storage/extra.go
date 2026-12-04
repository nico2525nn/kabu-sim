package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

func (s *Store) MarginDepositTx(ctx context.Context, tx *sql.Tx, accountID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT deposit_jpy FROM margin_positions WHERE account_id=? AND status='OPEN'`, accountID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(d))
	}
	return total, rows.Err()
}

func (s *Store) PreviousTradedObservation(ctx context.Context, instrumentID string, from, before, receivedBy time.Time) (decimal.Decimal, time.Time, error) {
	var price, marketTime string
	err := s.DB.QueryRowContext(ctx, `SELECT price,market_time FROM observations
		WHERE instrument_id=? AND price_basis='TRADED' AND stale=0
		  AND julianday(market_time)>=julianday(?) AND julianday(market_time)<julianday(?) AND julianday(received_at)<=julianday(?)
		ORDER BY julianday(market_time) DESC,id DESC LIMIT 1`, instrumentID, fmtTime(from), fmtTime(before), fmtTime(receivedBy)).Scan(&price, &marketTime)
	if err != nil {
		return decimal.Zero, time.Time{}, err
	}
	return dec(price), parseTime(marketTime), nil
}

func (s *Store) AvailableCashPlain(ctx context.Context, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	return s.AvailableCash(ctx, accountID, ccy)
}

func (s *Store) OpenOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE account_id=? AND status IN ('PENDING','ACTIVE') ORDER BY created_at`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) ReservedCashOtherTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency, excludeOrderID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT amount FROM reservations WHERE account_id=? AND kind='CASH' AND currency=? AND status='ACTIVE' AND order_id<>?`, accountID, ccy, excludeOrderID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(a))
	}
	return total, rows.Err()
}

func (s *Store) ReservedSharesOtherTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID, excludeOrderID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE account_id=? AND kind='SHARES' AND instrument_id=? AND margin_position_id='' AND status='ACTIVE' AND order_id<>?`, accountID, instrumentID, excludeOrderID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}

func (s *Store) ReservedPositionOtherTx(ctx context.Context, tx *sql.Tx, positionID, excludeOrderID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE margin_position_id=? AND status='ACTIVE' AND order_id<>?`, positionID, excludeOrderID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}

func (s *Store) HoldingsTx(ctx context.Context, tx *sql.Tx, accountID string) ([]Holding, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,
		transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at FROM holdings WHERE account_id=? AND quantity<>'0'`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Holding{}
	for rows.Next() {
		var h Holding
		var qty, avg, basis, tv, tq, opened, updated string
		if err := rows.Scan(&h.ID, &h.AccountID, &h.InstrumentID, &h.Symbol, &h.Name, &h.Market, &h.Currency, &qty, &avg, &basis, &tv, &tq, &h.TransferCount, &opened, &updated); err != nil {
			return nil, err
		}
		h.Quantity, h.AvgCost, h.CostBasisNative, h.TransferredValueJPY, h.TransferredQuantity = dec(qty), dec(avg), dec(basis), dec(tv), dec(tq)
		h.QuantityS, h.AvgCostS, h.CostBasisNativeS, h.TransferredValueJPYS, h.TransferredQuantityS = qty, avg, basis, tv, tq
		h.OpenedAt, h.UpdatedAt = parseTime(opened), parseTime(updated)
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) HoldingQuantityTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID string) (decimal.Decimal, error) {
	var q string
	err := tx.QueryRowContext(ctx, `SELECT quantity FROM holdings WHERE account_id=? AND instrument_id=?`, accountID, instrumentID).Scan(&q)
	if err != nil {
		if err == sql.ErrNoRows {
			return decimal.Zero, nil
		}
		return decimal.Zero, err
	}
	return dec(q), nil
}

func (s *Store) ReservedSharesOtherGroupTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID, excludeOrderID, ocoGroup string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE account_id=? AND kind='SHARES' AND instrument_id=? AND margin_position_id='' AND status='ACTIVE'
		AND order_id<>? AND (?='' OR order_id NOT IN (SELECT id FROM orders WHERE oco_group=?))`, accountID, instrumentID, excludeOrderID, ocoGroup, ocoGroup)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}

func (s *Store) ReservedPositionOtherGroupTx(ctx context.Context, tx *sql.Tx, positionID, excludeOrderID, ocoGroup string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE margin_position_id=? AND status='ACTIVE'
		AND order_id<>? AND (?='' OR order_id NOT IN (SELECT id FROM orders WHERE oco_group=?))`, positionID, excludeOrderID, ocoGroup, ocoGroup)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}
