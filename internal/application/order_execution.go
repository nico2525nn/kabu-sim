package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// ---- matching ----

func (s *Service) fillOrderTx(ctx context.Context, tx *sql.Tx, o *storage.Order, quote storage.Quote, determination string) (bool, storage.Fill, error) {
	if !o.Status.Open() {
		return false, storage.Fill{}, nil
	}
	now := s.now()
	if o.ExpiresAt != nil && !o.ExpiresAt.After(now) {
		// Maintenance owns the status transition, reservation release and notice.
		return false, storage.Fill{}, nil
	}
	open, _, _, _ := s.Rules.SessionAt(o.Market, now)
	if !open {
		return false, storage.Fill{}, nil
	}
	if !s.fullQuoteEligible(quote, o.Market, now) {
		return false, storage.Fill{}, nil
	}
	if determination != "CONFIRMATION_QUOTE" && (quote.MarketTime.Before(o.AcceptedAt) || quote.ReceivedAt.Before(o.AcceptedAt)) {
		return false, storage.Fill{}, nil
	}
	// Parent entry not yet filled: bracket children must stay dormant.
	if o.ParentID != "" {
		parent, err := s.Store.OrderTx(ctx, tx, o.ParentID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return false, storage.Fill{}, err
		}
		if err != nil || parent.Status != trading.Filled {
			return false, storage.Fill{}, nil
		}
		if o.Status == trading.Pending {
			o.Status = trading.Active
			o.ActivatedAt = &now
			if err := s.Store.UpdateOrderTx(ctx, tx, o, "ACTIVATED", "parent filled"); err != nil {
				return false, storage.Fill{}, err
			}
		}
	}
	fillable, price := trading.Fillable(trading.Request{Side: o.Side, Type: o.Type, LimitPrice: o.LimitPrice, StopPrice: o.StopPrice}, quote.Price)
	if !fillable || !price.IsPositive() {
		return false, storage.Fill{}, nil
	}
	if o.Type == trading.Stop {
		o.TriggeredAt = &now
		determination = "STOP_TRIGGERED"
	}
	// Execute.
	f, err := s.executeFillTx(ctx, tx, o, quote, determination, price)
	if err != nil {
		return false, storage.Fill{}, err
	}
	return true, f, nil
}

// fullQuoteEligible is the common execution gate for full-mode orders. It
// prevents a historical value that merely arrived now from filling at Monday's
// open, and keeps stale/split-adjusted series out of live execution. Easy mode
// intentionally has a separate displayed-last-price policy.
func (s *Service) fullQuoteEligible(q storage.Quote, market rules.Market, now time.Time) bool {
	if q.Stale || !q.Price.IsPositive() || q.PriceBasis != "TRADED" {
		return false
	}
	open, start, end, _ := s.Rules.SessionAt(market, now)
	if !open || q.MarketTime.Before(start) || !q.MarketTime.Before(end) {
		return false
	}
	age := now.Sub(q.MarketTime)
	if age < -storage.MaxQuoteClockSkew || age > 30*time.Minute {
		return false
	}
	return true
}

func (s *Service) positionForOrderTx(ctx context.Context, tx *sql.Tx, o *storage.Order) (storage.MarginPosition, error) {
	if o.MarginPositionID != "" {
		return s.marginPositionForCloseTx(ctx, tx, o.MarginPositionID, o.AccountID, o.InstrumentID, o.Side)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM margin_positions WHERE account_id=? AND instrument_id=? AND status='OPEN' ORDER BY original_opened_at LIMIT 2`, o.AccountID, o.InstrumentID)
	if err != nil {
		return storage.MarginPosition{}, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return storage.MarginPosition{}, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return storage.MarginPosition{}, err
	}
	if len(ids) != 1 {
		return storage.MarginPosition{}, storage.Err("INSUFFICIENT_POSITION_AT_FILL", "返済可能な建玉が見つかりません", 409)
	}
	return s.marginPositionForCloseTx(ctx, tx, ids[0], o.AccountID, o.InstrumentID, o.Side)
}

func (s *Service) marginPositionForCloseTx(ctx context.Context, tx *sql.Tx, id, accountID, instrumentID string, side trading.Side) (storage.MarginPosition, error) {
	p, err := s.Store.MarginPositionTx(ctx, tx, id)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return storage.MarginPosition{}, err
	}
	if errors.Is(err, storage.ErrNotFound) || p.AccountID != accountID || p.InstrumentID != instrumentID || p.Status != "OPEN" || !p.Quantity.IsPositive() ||
		!(p.Side == "LONG" && side == trading.Sell || p.Side == "SHORT" && side == trading.Buy) {
		return storage.MarginPosition{}, storage.Err("INSUFFICIENT_POSITION_AT_FILL", "指定された建玉は返済できません", 409)
	}
	return p, nil
}

func (s *Service) activateChildrenTx(ctx context.Context, tx *sql.Tx, parent *storage.Order) error {
	children, err := s.Store.Children(ctx, tx, parent.ID)
	if err != nil || len(children) == 0 {
		return err
	}
	now := s.now()
	open, _, _, _ := s.Rules.SessionAt(parent.Market, now)
	leaderReserved := false
	for i := range children {
		ch := &children[i]
		ch.Status = trading.Active
		if !open {
			ch.Status = trading.Pending
		}
		ch.ActivatedAt = &now
		if err := s.Store.UpdateOrderTx(ctx, tx, ch, "ACTIVATED", "parent filled"); err != nil {
			return err
		}
		if !leaderReserved {
			r := &storage.Reservation{AccountID: ch.AccountID, OrderID: ch.ID, Kind: "SHARES", Currency: ch.Currency, Quantity: ch.Quantity,
				InstrumentID: ch.InstrumentID, MarginPositionID: ch.MarginPositionID}
			if err := s.Store.InsertReservationTx(ctx, tx, r); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE orders SET reserved_quantity=?,updated_at=? WHERE id=?`, ch.Quantity.String(), now.UTC().Format(time.RFC3339Nano), ch.ID); err != nil {
				return err
			}
			ch.ReservedQuantity = ch.Quantity
			ch.ReservedQuantityS = ch.Quantity.String()
			leaderReserved = true
		}
	}
	return nil
}

// EvaluateQuote processes a newly received observation. It intentionally uses
// only orders open at that observation; it never seeks historical bars to
// backfill a fill except for the explicit OCO ambiguity policy.
//
// Each order, OCO group and alert stands alone: one that fails is reported and
// the rest are still evaluated.
func (s *Service) EvaluateQuote(ctx context.Context, instrumentID string, q storage.Quote) error {
	orders, err := s.Store.OpenOrdersForInstrument(ctx, instrumentID)
	if err != nil {
		return errors.Join(err, s.evaluateAlerts(ctx, instrumentID, q))
	}
	var errs []error
	groups := map[string][]storage.Order{}
	for _, o := range orders {
		if o.OCOGroup != "" {
			groups[o.OCOGroup] = append(groups[o.OCOGroup], o)
			continue
		}
		if open, _, _, _ := s.Rules.SessionAt(o.Market, s.now()); !open {
			continue
		}
		if err := s.evaluateOrder(ctx, o, q); err != nil {
			errs = append(errs, fmt.Errorf("order %s: %w", o.ID, err))
		}
	}
	for group, legs := range groups {
		if err := s.evaluateOCOGroup(ctx, group, legs, q); err != nil {
			errs = append(errs, fmt.Errorf("OCO group %s: %w", group, err))
		}
	}
	return errors.Join(append(errs, s.evaluateAlerts(ctx, instrumentID, q))...)
}

// evaluateOrder fills one order without an OCO sibling if the quote allows it. An
// order that can no longer be paid for is rejected.
func (s *Service) evaluateOrder(ctx context.Context, o storage.Order, q storage.Quote) error {
	if o.ParentID != "" {
		parent, err := s.Store.Order(ctx, o.ParentID)
		if err != nil {
			return fmt.Errorf("read parent %s: %w", o.ParentID, err)
		}
		if parent.Status != trading.Filled {
			return nil
		}
	}
	var fill storage.Fill
	var rejected *storage.Order
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		fresh, err := s.Store.OrderTx(ctx, tx, o.ID)
		if err != nil {
			return err
		}
		if !fresh.Status.Open() {
			return nil
		}
		// A reserved order is activated by the next session open job; the first
		// live observation of that session can also activate it.
		fresh.Status = trading.Active
		filled, f, err := s.fillOrderTx(ctx, tx, &fresh, q, "OBSERVATION")
		if err != nil {
			var ae *storage.AppError
			if errors.As(err, &ae) && (ae.Code == "INSUFFICIENT_CASH_AT_FILL" || ae.Code == "INSUFFICIENT_POSITION_AT_FILL") {
				prev := fresh.Status
				fresh.Status = trading.Rejected
				fresh.RejectReason = ae.Message
				if uerr := s.Store.UpdateOrderTx(ctx, tx, &fresh, "REJECTED", ae.Message); uerr != nil {
					return uerr
				}
				rejected = &fresh
				return s.Store.ReleaseReservationsTx(ctx, tx, fresh.ID, string(prev))
			}
			return err
		}
		if filled {
			fill = f
		}
		return nil
	})
	if err != nil {
		return err
	}
	if fill.ID != "" {
		s.notifyExecution(ctx, fill)
	}
	if rejected != nil {
		s.publishObservedOrder(ctx, *rejected)
	}
	return nil
}

func (s *Service) evaluateOCOGroup(ctx context.Context, group string, legs []storage.Order, q storage.Quote) error {
	forced := ""
	if len(legs) >= 2 {
		if leg, why := s.resolveOCOBeforeTx(ctx, legs, q); leg != "" {
			forced = leg + ":" + why
		}
	}
	var fill storage.Fill
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		filled, f, err := s.evaluateOCOGroupTx(ctx, tx, group, q, "OBSERVATION", forced)
		if err == nil && filled {
			fill = f
		}
		return err
	})
	if err != nil {
		return err
	}
	if fill.ID != "" {
		s.notifyExecution(ctx, fill)
	}
	return nil
}

func (s *Service) evaluateAlerts(ctx context.Context, instrumentID string, q storage.Quote) error {
	alerts, err := s.Store.ActiveAlertsForInstrument(ctx, instrumentID)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range alerts {
		hit := (a.Condition == "ABOVE" && q.Price.GreaterThanOrEqual(a.Price)) || (a.Condition == "BELOW" && q.Price.LessThanOrEqual(a.Price))
		if !hit {
			continue
		}
		if err := s.fireAlert(ctx, a, q.Price.String(), fmt.Sprintf("%s（%s）が %s に到達しました", s.instrumentLabel(ctx, instrumentID, a.Symbol), a.Symbol, displayPrice(q.Price, q.Currency)),
			map[string]any{"instrumentId": instrumentID, "price": q.Price.String(), "alertId": a.ID}); err != nil {
			errs = append(errs, fmt.Errorf("alert %s: %w", a.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) CancelOrder(ctx context.Context, userID, orderID string) (storage.Order, error) {
	o, err := s.Store.OrderOwned(ctx, userID, orderID)
	if err != nil {
		return storage.Order{}, storage.NotFoundAs(err, storage.Err("ORDER_NOT_FOUND", "注文が見つかりません", 404))
	}
	if !o.Status.Open() {
		return storage.Order{}, storage.Err("ORDER_NOT_OPEN", "この注文は取消できません", 409)
	}
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		fresh, err := s.Store.OrderTx(ctx, tx, o.ID)
		if err != nil {
			return err
		}
		if !fresh.Status.Open() {
			return storage.Err("ORDER_NOT_OPEN", "この注文は取消できません", 409)
		}
		prev := fresh.Status
		fresh.Status = trading.Cancelled
		fresh.ReservedCashAmount, fresh.ReservedQuantity = decimal.Zero, decimal.Zero
		if err := s.Store.UpdateOrderTx(ctx, tx, &fresh, "CANCELLED", "user"); err != nil {
			return err
		}
		if err := s.Store.ReleaseReservationsTx(ctx, tx, fresh.ID, string(prev)); err != nil {
			return err
		}
		children, err := s.Store.Children(ctx, tx, fresh.ID)
		if err != nil {
			return err
		}
		for i := range children {
			pv := children[i].Status
			children[i].Status = trading.Cancelled
			if err := s.Store.UpdateOrderTx(ctx, tx, &children[i], "CANCELLED", "parent cancelled"); err != nil {
				return err
			}
			if err := s.Store.ReleaseReservationsTx(ctx, tx, children[i].ID, string(pv)); err != nil {
				return err
			}
		}
		if fresh.OCOGroup != "" {
			if err := s.cancelOCOGroupTx(ctx, tx, fresh.OCOGroup, fresh.ID, "OCO sibling cancelled"); err != nil {
				return err
			}
		}
		return s.Store.BumpAccountVersion(ctx, tx, fresh.AccountID)
	})
	if err != nil {
		return storage.Order{}, err
	}
	s.PublishUser(userID, "order.updated", map[string]any{"orderId": o.ID, "status": "CANCELLED", "accountId": o.AccountID})
	s.PublishUser(userID, "account.updated", map[string]any{"accountId": o.AccountID})
	o.Status = trading.Cancelled
	o.ReservedCashAmount, o.ReservedCashAmountS = decimal.Zero, "0"
	o.ReservedQuantity, o.ReservedQuantityS = decimal.Zero, "0"
	return o, nil
}

func (s *Service) Orders(ctx context.Context, userID, accountID string, statuses []string, limit int, beforeID string) ([]storage.Order, string, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return nil, "", storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	return s.Store.ListOrdersPage(ctx, accountID, statuses, limit, beforeID)
}

func (s *Service) Order(ctx context.Context, userID, orderID string) (storage.Order, []storage.Fill, error) {
	o, err := s.Store.OrderOwned(ctx, userID, orderID)
	if err != nil {
		return storage.Order{}, nil, storage.NotFoundAs(err, storage.Err("ORDER_NOT_FOUND", "注文が見つかりません", 404))
	}
	fills, err := s.Store.Fills(ctx, o.AccountID, o.ID, 50)
	return o, fills, err
}

func (s *Service) publishObservedOrder(ctx context.Context, o storage.Order) string {
	var userID string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT user_id FROM accounts WHERE id=?`, o.AccountID).Scan(&userID); err != nil {
		return ""
	}
	s.PublishUser(userID, "order.updated", map[string]any{"orderId": o.ID, "status": string(o.Status), "accountId": o.AccountID})
	return userID
}

func (s *Service) notifyExecution(ctx context.Context, f storage.Fill) {
	o, err := s.Store.Order(ctx, f.OrderID)
	if err != nil {
		return
	}
	userID := s.publishObservedOrder(ctx, o)
	if userID == "" {
		return
	}
	name := s.instrumentLabel(ctx, o.InstrumentID, o.Symbol)
	title := name + " " + tradeVerb(o) + "が約定しました"
	body := fmt.Sprintf("%s %s @ %s", o.Symbol, displayQuantity(f.Quantity), displayPrice(f.Price, f.Currency))
	s.notifyOnce(ctx, userID, "EXECUTION", title, body, map[string]any{"orderId": o.ID, "accountId": o.AccountID,
		"fillId": f.ID}, "fill:"+f.ID)
}

func (s *Service) estimateForDisplay(ctx context.Context, userID string, in OrderInput) (OrderEstimate, error) {
	return s.EstimateOrder(ctx, userID, in)
}

func absDecimal(d decimal.Decimal) decimal.Decimal {
	if d.IsNegative() {
		return d.Neg()
	}
	return d
}
