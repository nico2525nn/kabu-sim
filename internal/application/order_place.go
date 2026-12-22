package application

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

func (s *Service) PlaceFull(ctx context.Context, userID string, in OrderInput) (OrderEstimate, []storage.Order, []storage.Fill, error) {
	return s.PlaceFullWithKey(ctx, userID, in, nil)
}

func (s *Service) PlaceFullWithKey(ctx context.Context, userID string, in OrderInput, meta *IdemMeta) (OrderEstimate, []storage.Order, []storage.Fill, error) {
	// Fields in the order of the handler's response: a repeat gets the same bytes.
	type receipt struct {
		Estimate OrderEstimate   `json:"estimate"`
		Fills    []storage.Fill  `json:"fills"`
		Orders   []storage.Order `json:"orders"`
	}
	typ := strings.ToUpper(strings.TrimSpace(in.Type))
	if typ == "" {
		typ = "MARKET"
	}
	in.Type = typ
	ec, err := s.buildEstimate(ctx, userID, in, false)
	if err != nil {
		return OrderEstimate{}, nil, nil, err
	}
	view := s.estimateView(ec, in)
	if !ec.estimate.CanSubmit {
		msg := "注文を確認できません"
		if len(ec.estimate.Reasons) > 0 {
			msg = strings.Join(ec.estimate.Reasons, " / ")
		}
		return view, nil, nil, storage.Err("ORDER_NOT_SUBMITTABLE", msg, 409)
	}
	now := s.now()
	expiry := s.orderExpiry(ec.in.Market, ec.req.TIF, in.ValidUntil, now)
	if in.ValidUntil != "" && ec.req.TIF == trading.GTD {
		vu, err := time.Parse(time.RFC3339, in.ValidUntil)
		if err != nil || !vu.After(now) {
			return view, nil, nil, storage.Err("VALIDATION", "期限には未来の日時を指定してください", 400)
		}
	}
	if ec.req.TIF == trading.GTD && in.ValidUntil == "" {
		return view, nil, nil, storage.Err("VALIDATION", "期限を指定してください", 400)
	}
	if ec.req.TIF == trading.Day && expiry == nil {
		return view, nil, nil, storage.Err("VALIDATION", "取引時間を判定できません", 400)
	}
	status := trading.Pending
	if ec.marketOpen {
		status = trading.Active
	}
	var orders []storage.Order
	fills := make([]storage.Fill, 0)
	ocoGroup := ""
	if typ == "OCO" || ec.n.hasExit() {
		ocoGroup = storage.NewID("oco")
	}
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		var saved receipt
		if done, err := s.Store.ReplayTx(ctx, tx, userID, meta, &saved); err != nil || done {
			view, orders, fills = saved.Estimate, saved.Orders, saved.Fills
			return err
		}
		saveReceipt := func() error {
			for i := range orders {
				fresh, err := s.Store.OrderTx(ctx, tx, orders[i].ID)
				if err != nil {
					return err
				}
				orders[i] = fresh
			}
			view = s.estimateView(ec, in)
			return s.Store.SaveReceiptTx(ctx, tx, userID, meta, 201, receipt{Estimate: view, Orders: orders, Fills: fills})
		}
		acc, err := s.Store.AccountOwnedTx(ctx, tx, userID, ec.account.ID)
		if err != nil {
			return err
		}
		if in.ExpectedVersion > 0 && acc.Version != in.ExpectedVersion {
			return storage.Err("VERSION_CONFLICT", "口座が更新されました。再読み込みしてください。", 409)
		}
		if acc.Mode != rules.Full && !(acc.Mode == rules.Easy && ec.req.Product == rules.Margin && ec.req.Effect == rules.Close) {
			return storage.Err("MODE_BLOCKED", "この口座では本格注文を発行できません", 409)
		}
		if err := s.admitEstimateTx(ctx, tx, &ec); err != nil {
			return err
		}
		if typ == "OCO" {
			leader := s.newOrder(ec, status, "", "", "", expiry)
			leader.OCOGroup, leader.ExitKind = ocoGroup, "TP"
			leader.Type, leader.LimitPrice, leader.StopPrice = trading.Limit, ec.n.limitPrice, decimal.Zero
			sibling := s.newOrder(ec, status, "", "", "", expiry)
			sibling.OCOGroup, sibling.ExitKind = ocoGroup, "SL"
			sibling.Type, sibling.StopPrice, sibling.LimitPrice = trading.Stop, ec.n.stopPrice, decimal.Zero
			for _, o := range []*storage.Order{&leader, &sibling} {
				if err := s.Store.InsertOrderTx(ctx, tx, o); err != nil {
					return err
				}
			}
			if err := s.reserveEntryTx(ctx, tx, &leader, &ec); err != nil {
				return err
			}
			orders = append(orders, leader, sibling)
			if ec.marketOpen && s.now().Sub(ec.quote.ReceivedAt) <= s.FullQuoteMaxAge {
				filled, f, err := s.evaluateOCOGroupTx(ctx, tx, ocoGroup, ec.quote, "CONFIRMATION_QUOTE", "")
				if err != nil {
					return err
				}
				if filled {
					fills = append(fills, f)
				}
			}
			return saveReceipt()
		}
		parent := s.newOrder(ec, status, "", "", "", expiry)
		parent.TakeProfitPrice = ec.n.takeProfit
		parent.StopLossPrice = ec.n.stopLoss
		bracket := ec.req.Effect == rules.Open && (ec.req.Side == trading.Buy || (ec.req.Product == rules.Margin && ec.req.Side == trading.Sell)) && (parent.TakeProfitPrice.IsPositive() || parent.StopLossPrice.IsPositive())
		// The entry parent is linked to its exits by parent_id only. The exit
		// siblings form a separate OCO group; the parent must never be evaluated
		// as a mutual-exclusion leg.
		exitGroup := ""
		if bracket {
			exitGroup = ocoGroup
		}
		if err := s.Store.InsertOrderTx(ctx, tx, &parent); err != nil {
			return err
		}
		if err := s.reserveEntryTx(ctx, tx, &parent, &ec); err != nil {
			return err
		}
		orders = append(orders, parent)
		if bracket {
			if parent.TakeProfitPrice.IsPositive() {
				tp := s.newExitOrder(ec, parent, "TP", trading.Limit, parent.TakeProfitPrice, decimal.Zero, expiry)
				tp.OCOGroup = exitGroup
				if err := s.Store.InsertOrderTx(ctx, tx, &tp); err != nil {
					return err
				}
				orders = append(orders, tp)
			}
			if parent.StopLossPrice.IsPositive() {
				sl := s.newExitOrder(ec, parent, "SL", trading.Stop, decimal.Zero, parent.StopLossPrice, expiry)
				sl.OCOGroup = exitGroup
				if err := s.Store.InsertOrderTx(ctx, tx, &sl); err != nil {
					return err
				}
				orders = append(orders, sl)
			}
		}
		if ec.marketOpen && s.now().Sub(ec.quote.ReceivedAt) <= s.FullQuoteMaxAge {
			filled, f, err := s.fillOrderTx(ctx, tx, &parent, ec.quote, "CONFIRMATION_QUOTE")
			if err != nil {
				return err
			}
			if filled {
				fills = append(fills, f)
			}
		}
		return saveReceipt()
	})
	if err != nil {
		return view, nil, nil, err
	}
	for _, f := range fills {
		s.notifyExecution(ctx, f)
	}
	for _, o := range orders {
		if o.Status != trading.Filled {
			s.PublishUser(userID, "order.updated", map[string]any{"orderId": o.ID, "status": o.Status, "accountId": o.AccountID})
		}
	}
	return view, orders, fills, nil
}

// admitEstimateTx revalidates the frozen estimate against balances inside the
// same transaction that creates reservations. This closes the concurrent
// admission race that a pre-transaction estimate cannot close.
func (s *Service) admitEstimateTx(ctx context.Context, tx *sql.Tx, ec *estimateContext) error {
	req := ec.req
	if req.Product == rules.Margin && req.Effect == rules.Close {
		if ec.marginPos == nil {
			return storage.Err("POSITION_REQUIRED", "返済する建玉を指定してください", 409)
		}
		p, err := s.marginPositionForCloseTx(ctx, tx, ec.marginPos.ID, ec.account.ID, ec.in.ID, req.Side)
		if err != nil {
			return err
		}
		reserved, err := s.Store.ReservedPositionOtherTx(ctx, tx, p.ID, "")
		if err != nil {
			return err
		}
		if p.Quantity.Sub(reserved).LessThan(ec.estimate.Quantity) {
			return storage.Err("INSUFFICIENT_POSITION", "返済可能な建玉が不足しています", 409)
		}
		return nil
	}
	if req.Side == trading.Buy || (req.Product == rules.Margin && req.Effect == rules.Open) {
		ccy := ec.estimate.ReservationCurrency
		if !ccy.Valid() {
			ccy = money.JPY
		}
		cash, err := s.Store.CashTx(ctx, tx, ec.account.ID, ccy)
		if err != nil {
			return err
		}
		reserved, err := s.Store.ReservedCashTx(ctx, tx, ec.account.ID, ccy)
		if err != nil {
			return err
		}
		if cash.Sub(reserved).LessThan(ec.estimate.RequiredCash.Amount) {
			return storage.Err("INSUFFICIENT_CASH", "拘束を除いた買付余力が不足しています", 409)
		}
		return nil
	}
	// Cash sale: shares are reserved, not cash.
	reserved, err := s.Store.ReservedSharesTx(ctx, tx, ec.account.ID, ec.in.ID)
	if err != nil {
		return err
	}
	available := decimal.Zero
	hs, err := s.Store.HoldingsTx(ctx, tx, ec.account.ID)
	if err != nil {
		return err
	}
	for _, h := range hs {
		if h.InstrumentID == ec.in.ID {
			available = h.Quantity
			break
		}
	}
	if available.Sub(reserved).LessThan(ec.estimate.Quantity) {
		return storage.Err("INSUFFICIENT_QUANTITY", "売却可能な株数が不足しています", 409)
	}
	return nil
}

func (s *Service) newOrder(ec estimateContext, status trading.Status, parentID, group, exitKind string, expiry *time.Time) storage.Order {
	now := s.now()
	o := storage.Order{AccountID: ec.account.ID, InstrumentID: ec.in.ID, Symbol: ec.in.LocalSymbol, Name: ec.in.Name, Market: ec.in.Market,
		Currency: ec.in.Currency, Side: ec.req.Side, Product: ec.req.Product, Effect: ec.req.Effect, Type: ec.req.Type, Quantity: ec.estimate.Quantity,
		Status: status, TIF: ec.req.TIF, Mode: ec.account.Mode, SettlementCurrency: ec.settle, Memo: ec.req.Memo, ParentID: parentID,
		OCOGroup: group, ExitKind: exitKind, MarginPositionID: ec.req.MarginPositionID, RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version,
		CreatedAt: now, AcceptedAt: now, ExpiresAt: expiry}
	if ec.marginPos != nil && ec.req.Product == rules.Margin && ec.req.Effect == rules.Close {
		o.MarginPositionID = ec.marginPos.ID
	}
	o.LimitPrice, o.StopPrice = ec.req.LimitPrice, ec.req.StopPrice
	return o
}

func (s *Service) newExitOrder(ec estimateContext, parent storage.Order, kind string, typ trading.OrderType, limit, stop decimal.Decimal, expiry *time.Time) storage.Order {
	side := trading.Sell
	if parent.Side == trading.Sell {
		side = trading.Buy
	}
	now := s.now()
	o := storage.Order{AccountID: ec.account.ID, InstrumentID: ec.in.ID, Symbol: ec.in.LocalSymbol, Name: ec.in.Name, Market: ec.in.Market,
		Currency: ec.in.Currency, Side: side, Product: parent.Product, Effect: rules.Close, Type: typ, Quantity: parent.Quantity,
		Status: trading.Pending, TIF: parent.TIF, Mode: ec.account.Mode, SettlementCurrency: ec.settle, ParentID: parent.ID,
		OCOGroup: parent.OCOGroup, ExitKind: kind, LimitPrice: limit, StopPrice: stop, RuleProfile: parent.RuleProfile, RuleVersion: parent.RuleVersion,
		CreatedAt: now, AcceptedAt: now, ExpiresAt: expiry, Memo: parent.Memo}
	return o
}

func validateExitPrices(ref decimal.Decimal, side trading.Side, limit, stop decimal.Decimal) error {
	if side == trading.Sell {
		if limit.IsPositive() && !limit.GreaterThan(ref) {
			return storage.Err("VALIDATION", "利益確定の売り指値は現在価格より上にしてください", 400)
		}
		if stop.IsPositive() && !stop.LessThan(ref) {
			return storage.Err("VALIDATION", "損切りの売り逆指値は現在価格より下にしてください", 400)
		}
	} else {
		if limit.IsPositive() && !limit.LessThan(ref) {
			return storage.Err("VALIDATION", "利益確定の買い指値は現在価格より下にしてください", 400)
		}
		if stop.IsPositive() && !stop.GreaterThan(ref) {
			return storage.Err("VALIDATION", "損切りの買い逆指値は現在価格より上にしてください", 400)
		}
	}
	return nil
}

func (s *Service) reserveEntryTx(ctx context.Context, tx *sql.Tx, o *storage.Order, ec *estimateContext) error {
	isMarginClose := o.Product == rules.Margin && o.Effect == rules.Close
	if !isMarginClose && (o.Side == trading.Buy || (o.Product == rules.Margin && o.Effect == rules.Open)) {
		cur := ec.settle
		amt := ec.estimate.RequiredCash
		if ec.req.Product == rules.Margin && ec.req.Effect == rules.Open {
			cur = money.JPY
		}
		o.ReservedCashAmount, o.ReservedCashCurrency = amt.Amount, cur
		if cur != amt.Currency {
			o.ReservedCashCurrency = amt.Currency
		}
		o.ReservedCashAmountS = amt.Amount.String()
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET reserved_cash_amount=?,reserved_cash_currency=?,updated_at=? WHERE id=?`,
			o.ReservedCashAmount.String(), o.ReservedCashCurrency, s.now().UTC().Format(time.RFC3339Nano), o.ID); err != nil {
			return err
		}
		return s.Store.InsertReservationTx(ctx, tx, &storage.Reservation{AccountID: o.AccountID, OrderID: o.ID, Kind: "CASH",
			Currency: o.ReservedCashCurrency, Amount: o.ReservedCashAmount})
	}
	o.ReservedQuantity = ec.estimate.Quantity
	o.ReservedQuantityS = o.ReservedQuantity.String()
	if _, err := tx.ExecContext(ctx, `UPDATE orders SET reserved_quantity=?,updated_at=? WHERE id=?`, o.ReservedQuantity.String(), s.now().UTC().Format(time.RFC3339Nano), o.ID); err != nil {
		return err
	}
	r := &storage.Reservation{AccountID: o.AccountID, OrderID: o.ID, Kind: "SHARES", Currency: o.Currency, Quantity: o.ReservedQuantity,
		InstrumentID: o.InstrumentID, MarginPositionID: o.MarginPositionID}
	return s.Store.InsertReservationTx(ctx, tx, r)
}

func (s *Service) orderExpiry(market rules.Market, tif trading.TIF, validUntil string, now time.Time) *time.Time {
	switch tif {
	case trading.GTC:
		return nil
	case trading.GTD:
		if validUntil == "" {
			return nil
		}
		t, err := time.Parse(time.RFC3339, validUntil)
		if err != nil {
			return nil
		}
		return &t
	default:
		t, err := s.Rules.NextSessionClose(market, now)
		if err != nil {
			return nil
		}
		return &t
	}
}
