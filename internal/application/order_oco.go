package application

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/trading"
)

func (s *Service) cancelOCOGroupTx(ctx context.Context, tx *sql.Tx, group, exceptID, reason string) error {
	os, err := s.Store.OrdersForOCO(ctx, tx, group)
	if err != nil {
		return err
	}
	for i := range os {
		if os[i].ID == exceptID {
			continue
		}
		prev := os[i].Status
		os[i].Status = trading.Cancelled
		if err := s.Store.UpdateOrderTx(ctx, tx, &os[i], "CANCELLED", reason); err != nil {
			return err
		}
		if err := s.Store.ReleaseReservationsTx(ctx, tx, os[i].ID, string(prev)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) evaluateOCOGroupTx(ctx context.Context, tx *sql.Tx, group string, q storage.Quote, determination, forced string) (bool, storage.Fill, error) {
	os, err := s.Store.OrdersForOCO(ctx, tx, group)
	if err != nil {
		return false, storage.Fill{}, err
	}
	if len(os) == 0 {
		return false, storage.Fill{}, nil
	}
	open, _, _, _ := s.Rules.SessionAt(os[0].Market, s.now())
	if !open || !s.fullQuoteEligible(q, os[0].Market, s.now()) {
		return false, storage.Fill{}, nil
	}
	if q.MarketTime.Before(os[0].AcceptedAt) || q.ReceivedAt.Before(os[0].AcceptedAt) {
		return false, storage.Fill{}, nil
	}
	tp, sl := -1, -1
	for i := range os {
		o := &os[i]
		parentOK := true
		if o.ParentID != "" {
			parent, err := s.Store.OrderTx(ctx, tx, o.ParentID)
			if err != nil && !errors.Is(err, storage.ErrNotFound) {
				return false, storage.Fill{}, err
			}
			parentOK = err == nil && parent.Status == trading.Filled
		}
		if !parentOK {
			continue
		}
		if o.ExitKind == "TP" || o.Type == trading.Limit {
			if trading.TakeProfitTriggered(o.Side, o.LimitPrice, q.Price) {
				tp = i
			}
		}
		if o.ExitKind == "SL" || o.Type == trading.Stop {
			if trading.StopTriggered(o.Side, o.StopPrice, q.Price) {
				sl = i
			}
		}
	}
	if tp < 0 && sl < 0 {
		return false, storage.Fill{}, nil
	}
	forcedLeg, forcedReason := "", ""
	if forced != "" {
		parts := strings.SplitN(forced, ":", 2)
		forcedLeg = parts[0]
		if len(parts) == 2 {
			forcedReason = parts[1]
		}
		if forcedLeg == "TP" && tp < 0 {
			for i := range os {
				if os[i].ExitKind == "TP" || os[i].Type == trading.Limit {
					tp = i
				}
			}
		}
		if forcedLeg == "SL" && sl < 0 {
			for i := range os {
				if os[i].ExitKind == "SL" || os[i].Type == trading.Stop {
					sl = i
				}
			}
		}
	}
	chosen := tp
	det := determination
	if sl >= 0 && tp >= 0 {
		// Both legs were crossed in the interval. Finer data was consulted
		// before the transaction; if inconclusive, the pessimistic stop leg wins.
		chosen = sl
		det = determination + ":OCO_AMBIGUOUS_STOP"
		if forcedLeg == "TP" {
			chosen = tp
		} else if forcedLeg == "SL" {
			chosen = sl
		}
	} else if sl >= 0 {
		chosen = sl
		det = determination + ":STOP"
	} else {
		det = determination + ":TAKE_PROFIT"
	}
	if forcedReason != "" {
		det = determination + ":" + forcedReason
	}
	if chosen < 0 {
		return false, storage.Fill{}, nil
	}
	o := &os[chosen]
	if !o.Status.Open() {
		return false, storage.Fill{}, nil
	}
	if o.ExpiresAt != nil && !o.ExpiresAt.After(s.now()) {
		return false, storage.Fill{}, nil
	}
	var filled bool
	var f storage.Fill
	// A historical completion may require filling at the leg price even
	// though the current snapshot no longer crosses it. This is explicitly
	// labelled in the fill determination.
	if forcedLeg != "" {
		price := decimal.Zero
		if forcedLeg == "TP" {
			price = o.LimitPrice
		} else {
			price = o.StopPrice
		}
		if price.IsPositive() {
			f, err = s.executeFillTx(ctx, tx, o, q, det, price)
			filled = err == nil
		} else {
			filled, f, err = s.fillOrderTx(ctx, tx, o, q, det)
		}
	} else {
		filled, f, err = s.fillOrderTx(ctx, tx, o, q, det)
	}
	if err != nil {
		return false, storage.Fill{}, err
	}
	if filled {
		if err := s.cancelOCOGroupTx(ctx, tx, group, o.ID, "OCO sibling filled"); err != nil {
			return false, storage.Fill{}, err
		}
	}
	return filled, f, nil
}

// resolveOCOBeforeTx is called outside a database transaction. It only asks
// for finer data when both legs are crossed by this observation.
func (s *Service) resolveOCOBeforeTx(ctx context.Context, orders []storage.Order, q storage.Quote) (string, string) {
	var tp, sl *storage.Order
	parentOK := func(o *storage.Order) bool {
		if o.ParentID == "" {
			return true
		}
		p, err := s.Store.Order(ctx, o.ParentID)
		return err == nil && p.Status == trading.Filled
	}
	for i := range orders {
		o := &orders[i]
		if !o.Status.Open() || !parentOK(o) {
			continue
		}
		if o.ExitKind == "TP" || o.Type == trading.Limit {
			tp = o
		}
		if o.ExitKind == "SL" || o.Type == trading.Stop {
			sl = o
		}
	}
	if tp == nil || sl == nil {
		return "", ""
	}
	now := s.now()
	if !s.fullQuoteEligible(q, tp.Market, now) {
		return "", ""
	}
	_, start, _, _ := s.Rules.SessionAt(tp.Market, now)
	for _, leg := range []*storage.Order{tp, sl} {
		if leg.AcceptedAt.After(start) {
			start = leg.AcceptedAt
		}
		if leg.ActivatedAt != nil && leg.ActivatedAt.After(start) {
			start = *leg.ActivatedAt
		}
	}
	prev, prevAt, prevErr := s.Store.PreviousTradedObservation(ctx, tp.InstrumentID, start, q.MarketTime, q.ReceivedAt)
	tpCurrent := trading.TakeProfitTriggered(tp.Side, tp.LimitPrice, q.Price)
	slCurrent := trading.StopTriggered(sl.Side, sl.StopPrice, q.Price)
	both := tpCurrent && slCurrent
	if !both {
		// Both legs can be reached between two observations even though the
		// latest snapshot shows only one. Use the previous observation to
		// detect that interval; the finer-data policy then decides.
		if prevErr == nil && prev.IsPositive() {
			high, low := q.Price, q.Price
			if prev.GreaterThan(high) {
				high = prev
			}
			if prev.LessThan(low) {
				low = prev
			}
			if tp.Side == trading.Sell {
				both = high.GreaterThanOrEqual(tp.LimitPrice) && low.LessThanOrEqual(sl.StopPrice)
			} else {
				both = low.LessThanOrEqual(tp.LimitPrice) && high.GreaterThanOrEqual(sl.StopPrice)
			}
		}
	}
	if !both {
		return "", ""
	}
	if prevErr != nil {
		return "SL", "OCO_PREVIOUS_OBSERVATION_UNAVAILABLE_STOP"
	}
	leg, why := s.resolveOCOWithFinerData(ctx, *tp, *sl, prevAt, q)
	if leg == "" {
		return "SL", why
	}
	return leg, why
}

// resolveOCOWithFinerData asks the provider for one-minute bars between the
// previous observation and this observation. It is a deliberate history
// completion policy, not a claim that the real intra-bar order is known.
func (s *Service) resolveOCOWithFinerData(ctx context.Context, tp, sl storage.Order, startAt time.Time, q storage.Quote) (string, string) {
	in, err := s.Store.Instrument(ctx, tp.InstrumentID)
	if err != nil || s.Collector == nil {
		return "", "OCO_FINER_DATA_UNAVAILABLE_STOP"
	}
	resp, err := s.Collector.Bars(ctx, in.ProviderSymbol, "1m", "5d", false)
	if err != nil || len(resp.Bars) == 0 {
		return "", "OCO_FINER_DATA_UNAVAILABLE_STOP"
	}
	for _, b := range resp.Bars {
		t, err := time.Parse(time.RFC3339, b.Time)
		// Keep every bar that overlaps [startAt, q.MarketTime]. Observations a
		// few seconds apart sit inside one bar, so requiring whole bars would
		// leave nothing to decide with and always fall back to the stop.
		if err != nil || !t.Add(time.Minute).After(startAt) || t.After(q.MarketTime) {
			continue
		}
		hi, hiErr := decimal.NewFromString(b.High)
		lo, loErr := decimal.NewFromString(b.Low)
		if hiErr != nil || loErr != nil {
			return "", "OCO_FINER_DATA_UNAVAILABLE_STOP"
		}
		tpHit, slHit := false, false
		if tp.Side == trading.Sell {
			tpHit = hi.GreaterThanOrEqual(tp.LimitPrice)
			slHit = lo.LessThanOrEqual(sl.StopPrice)
		} else {
			tpHit = lo.LessThanOrEqual(tp.LimitPrice)
			slHit = hi.GreaterThanOrEqual(sl.StopPrice)
		}
		if tpHit && slHit {
			return "", "OCO_SAME_BAR_STOP"
		}
		if tpHit {
			return "TP", "OCO_1M_TAKE_PROFIT"
		}
		if slHit {
			return "SL", "OCO_1M_STOP"
		}
	}
	return "", "OCO_FINER_DATA_INCONCLUSIVE_STOP"
}
