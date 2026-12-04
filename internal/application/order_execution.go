package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

func (s *Service) PlaceFull(ctx context.Context, userID string, in OrderInput) (OrderEstimate, []storage.Order, []storage.Fill, error) {
	return s.placeFull(ctx, userID, in, nil)
}

func (s *Service) PlaceFullWithKey(ctx context.Context, userID string, in OrderInput, meta IdemMeta) (OrderEstimate, []storage.Order, []storage.Fill, error) {
	return s.placeFull(ctx, userID, in, &meta)
}

func (s *Service) placeFull(ctx context.Context, userID string, in OrderInput, meta *IdemMeta) (OrderEstimate, []storage.Order, []storage.Fill, error) {
	typ := strings.ToUpper(strings.TrimSpace(in.Type))
	if typ == "" {
		typ = "MARKET"
	}
	in.Type = typ
	ec, err := s.buildEstimate(ctx, userID, in, "full")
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
			return view, nil, nil, storage.Err("VALIDATION", "GTD expiry must be a future RFC3339 time", 400)
		}
	}
	if ec.req.TIF == trading.GTD && in.ValidUntil == "" {
		return view, nil, nil, storage.Err("VALIDATION", "GTD requires validUntil", 400)
	}
	if ec.req.TIF == trading.Day && expiry == nil {
		return view, nil, nil, storage.Err("VALIDATION", "could not determine session close", 400)
	}
	status := trading.Pending
	if ec.marketOpen {
		status = trading.Active
	}
	var orders []storage.Order
	fills := make([]storage.Fill, 0)
	ocoGroup := ""
	if typ == "OCO" || dec(in.TakeProfitPrice).IsPositive() || dec(in.StopLossPrice).IsPositive() {
		ocoGroup = storage.NewID("oco")
	}
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			if rec, ok, err := s.Store.IdempotencyTx(ctx, tx, userID, meta.Key); err != nil {
				return err
			} else if ok {
				if rec.RequestHash != meta.Hash {
					return storage.Err("IDEMPOTENCY_CONFLICT", "same key with different request", 409)
				}
				var cached struct {
					Estimate OrderEstimate   `json:"estimate"`
					Orders   []storage.Order `json:"orders"`
					Fills    []storage.Fill  `json:"fills"`
				}
				if err := json.Unmarshal([]byte(rec.ResponseBody), &cached); err != nil {
					return err
				}
				view, orders, fills = cached.Estimate, cached.Orders, cached.Fills
				return nil
			}
		}
		saveIdem := func() error {
			for i := range orders {
				fresh, err := s.Store.OrderTx(ctx, tx, orders[i].ID)
				if err != nil {
					return err
				}
				orders[i] = fresh
			}
			view = s.estimateView(ec, in)
			if meta == nil {
				return nil
			}
			body := mustJSON(map[string]any{"estimate": view, "orders": orders, "fills": fills})
			return s.Store.SaveIdempotencyTx(ctx, tx, userID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, body)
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
			leader.Type, leader.LimitPrice, leader.StopPrice = trading.Limit, dec(in.LimitPrice), decimal.Zero
			sibling := s.newOrder(ec, status, "", "", "", expiry)
			sibling.OCOGroup, sibling.ExitKind = ocoGroup, "SL"
			sibling.Type, sibling.StopPrice, sibling.LimitPrice = trading.Stop, dec(in.StopPrice), decimal.Zero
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
			return saveIdem()
		}
		parent := s.newOrder(ec, status, "", "", "", expiry)
		parent.TakeProfitPrice = dec(in.TakeProfitPrice)
		parent.StopLossPrice = dec(in.StopLossPrice)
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
		return saveIdem()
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
		if err != nil || parent.Status != trading.Filled {
			return false, storage.Fill{}, nil
		}
		if o.Status == trading.Pending {
			o.Status = trading.Active
			o.ActivatedAt = &now
			_ = s.Store.UpdateOrderTx(ctx, tx, o, "ACTIVATED", "parent filled")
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

func (s *Service) executeFillTx(ctx context.Context, tx *sql.Tx, o *storage.Order, q storage.Quote, determination string, price decimal.Decimal) (storage.Fill, error) {
	now := s.now()
	if price.IsZero() {
		price = q.Price
	}
	qty := o.Quantity
	if !qty.IsPositive() {
		return storage.Fill{}, storage.Err("VALIDATION", "order quantity is zero", 400)
	}
	in, err := s.Store.InstrumentTx(ctx, tx, o.InstrumentID)
	if err != nil {
		return storage.Fill{}, err
	}
	rs, err := s.ruleForTx(ctx, tx, o.RuleVersion)
	if err != nil {
		return storage.Fill{}, storage.Err("RULE_VERSION_UNAVAILABLE", "注文のルール版を復元できません", 409)
	}
	fxMid := decimal.NewFromInt(1)
	if in.Currency == money.USD {
		fxMid, err = s.Store.FXRateTx(ctx, tx)
		if err != nil {
			return storage.Fill{}, err
		}
	}
	settle := o.SettlementCurrency
	if !settle.Valid() {
		settle = in.Currency
	}
	fx := fxMid
	if in.Currency == money.USD && settle == money.JPY && o.Product != rules.Margin {
		if o.Side == trading.Buy {
			fx = rs.Fees.BuyUSD(fxMid)
		} else {
			fx = rs.Fees.SellUSD(fxMid)
		}
	}
	// Match EstimateOrder's native gross before fees and settlement conversion.
	gross := qty.Mul(price).Round(4)
	fee := rs.Fees.Compute(o.Market, o.Product, string(o.Side), money.Money{Amount: gross, Currency: in.Currency})
	feeNative := fee.Total.Amount
	feeJPY := feeNative
	if in.Currency == money.USD {
		feeJPY = feeNative.Mul(fxMid).Round(4)
	}
	f := storage.Fill{OrderID: o.ID, AccountID: o.AccountID, InstrumentID: in.ID, Symbol: in.LocalSymbol, Side: o.Side, Product: o.Product,
		Effect: o.Effect, Quantity: qty, Price: price, Currency: in.Currency, FXRate: fx, FeeNative: feeNative, FeeJPY: feeJPY.Round(4),
		SECFeeNative: fee.SECFee.Amount, SettlementCurrency: settle, PriceBasis: q.PriceBasis, QuoteTime: q.ReceivedAt, MarketTime: q.MarketTime,
		Determination: determination, FilledAt: now}
	if f.PriceBasis == "" {
		f.PriceBasis = "TRADED"
	}
	var settledJPY decimal.Decimal
	var newPositionID string
	var fillPositionID string

	switch {
	case o.Product == rules.Cash && o.Side == trading.Buy:
		totalNative := gross.Add(feeNative)
		variable := totalNative
		if settle == money.JPY && in.Currency == money.USD {
			variable = totalNative.Mul(fx)
		}
		variable = variable.Round(settle.Scale())
		f.SettledAmount = variable.String()
		cash, err := s.Store.CashTx(ctx, tx, o.AccountID, settle)
		if err != nil {
			return storage.Fill{}, err
		}
		otherReserved, err := s.Store.ReservedCashOtherTx(ctx, tx, o.AccountID, settle, o.ID)
		if err != nil {
			return storage.Fill{}, err
		}
		if cash.Sub(otherReserved).LessThan(variable) {
			return storage.Fill{}, storage.Err("INSUFFICIENT_CASH_AT_FILL", "他の注文の拘束を除くと約定資金が不足しています", 409)
		}
		if err := s.Store.AddCashTx(ctx, tx, o.AccountID, settle, variable.Neg(), "TRADE_BUY", o.ID); err != nil {
			return storage.Fill{}, err
		}
		if _, _, err := s.Store.BuyHoldingTx(ctx, tx, o.AccountID, in, qty, price, feeNative, o.ID); err != nil {
			return storage.Fill{}, err
		}
		if settle == money.JPY {
			settledJPY = variable
		} else {
			settledJPY = variable.Mul(fxMid).Round(0)
		}
	case o.Product == rules.Cash && o.Side == trading.Sell:
		proceeds := gross.Sub(feeNative)
		variable := proceeds
		if settle == money.JPY && in.Currency == money.USD {
			variable = proceeds.Mul(fx)
		}
		variable = variable.Round(settle.Scale())
		f.SettledAmount = variable.String()
		held, err := s.Store.HoldingQuantityTx(ctx, tx, o.AccountID, in.ID)
		if err != nil {
			return storage.Fill{}, err
		}
		otherReserved, err := s.Store.ReservedSharesOtherGroupTx(ctx, tx, o.AccountID, in.ID, o.ID, o.OCOGroup)
		if err != nil {
			return storage.Fill{}, err
		}
		if held.Sub(otherReserved).LessThan(qty) {
			return storage.Fill{}, storage.Err("INSUFFICIENT_POSITION_AT_FILL", "他の注文の拘束を除くと売却可能数が不足しています", 409)
		}
		if _, err := s.Store.SellHoldingTx(ctx, tx, o.AccountID, in, qty, price, feeNative, o.ID); err != nil {
			return storage.Fill{}, err
		}
		if err := s.Store.AddCashTx(ctx, tx, o.AccountID, settle, variable, "TRADE_SELL", o.ID); err != nil {
			return storage.Fill{}, err
		}
		if settle == money.JPY {
			settledJPY = variable
		} else {
			settledJPY = variable.Mul(fxMid).Round(0)
		}
	case o.Product == rules.Margin && o.Effect == rules.Open:
		mr := rs.ByMarket(o.Market)
		notionalJPY := gross.Mul(fxMid)
		deposit := notionalJPY.Mul(mr.Margin.InitialRate).Round(0)
		existing, err := s.Store.MarginDepositTx(ctx, tx, o.AccountID)
		if err != nil {
			return storage.Fill{}, err
		}
		if existing.Add(deposit).LessThan(mr.Margin.MinimumDepositJPY) {
			deposit = mr.Margin.MinimumDepositJPY.Sub(existing)
		}
		required := deposit.Add(feeJPY).Round(0)
		cash, err := s.Store.CashTx(ctx, tx, o.AccountID, money.JPY)
		if err != nil {
			return storage.Fill{}, err
		}
		otherReserved, err := s.Store.ReservedCashOtherTx(ctx, tx, o.AccountID, money.JPY, o.ID)
		if err != nil {
			return storage.Fill{}, err
		}
		if cash.Sub(otherReserved).LessThan(required) {
			return storage.Fill{}, storage.Err("INSUFFICIENT_CASH_AT_FILL", "他の拘束を除くと信用保証金が不足しています", 409)
		}
		if err := s.Store.AddCashTx(ctx, tx, o.AccountID, money.JPY, required.Neg(), "MARGIN_OPEN", o.ID); err != nil {
			return storage.Fill{}, err
		}
		side := "LONG"
		if o.Side == trading.Sell {
			side = "SHORT"
		}
		p := storage.MarginPosition{AccountID: o.AccountID, InstrumentID: in.ID, Symbol: in.LocalSymbol, Name: in.Name, Market: in.Market,
			Currency: in.Currency, Side: side, Quantity: qty, EntryPrice: price, FXRateOpen: fxMid, DepositJPY: deposit,
			AccruedInterestJPY: decimal.Zero, AccruedBorrowJPY: decimal.Zero, RealizedPNLJPY: decimal.Zero, OpenedAt: now, OriginalOpenedAt: now}
		if err := s.Store.CreateMarginPositionTx(ctx, tx, &p, rs.ID, rs.Version); err != nil {
			return storage.Fill{}, err
		}
		newPositionID = p.ID
		fillPositionID = p.ID
		settledJPY = notionalJPY.Round(0)
	case o.Product == rules.Margin && o.Effect == rules.Close:
		p, err := s.positionForOrderTx(ctx, tx, o)
		if err != nil {
			return storage.Fill{}, err
		}
		if p, err = s.Store.AccrueMarginPositionAsOfTx(ctx, tx, p.ID, now); err != nil {
			return storage.Fill{}, err
		}
		fillPositionID = p.ID
		otherReserved, err := s.Store.ReservedPositionOtherGroupTx(ctx, tx, p.ID, o.ID, o.OCOGroup)
		if err != nil {
			return storage.Fill{}, err
		}
		if p.Quantity.Sub(otherReserved).LessThan(qty) {
			return storage.Fill{}, storage.Err("INSUFFICIENT_POSITION_AT_FILL", "他の返済注文の拘束を除くと建玉が不足しています", 409)
		}
		depositShare := p.DepositJPY.Mul(qty).Div(p.Quantity).Round(4)
		transferredBasisShare := decimal.Zero
		if p.TransferCount > 0 || !p.TransferredValueJPY.IsZero() {
			transferredBasisShare = p.TransferredValueJPY.Mul(qty).Div(p.Quantity).Round(4)
		}
		accruedTotal := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY)
		accruedShare := accruedTotal.Mul(qty).Div(p.Quantity).Round(4)
		var pnlNative decimal.Decimal
		if p.Side == "SHORT" {
			pnlNative = p.EntryPrice.Sub(price).Mul(qty)
		} else {
			pnlNative = price.Sub(p.EntryPrice).Mul(qty)
		}
		realizedJPY := pnlNative.Mul(fxMid)
		cashDelta := depositShare.Add(realizedJPY).Sub(accruedShare).Sub(feeJPY).Round(0)
		if err := s.Store.AddCashTx(ctx, tx, o.AccountID, money.JPY, cashDelta, "MARGIN_CLOSE", o.ID); err != nil {
			return storage.Fill{}, err
		}
		p.Quantity = p.Quantity.Sub(qty)
		p.DepositJPY = p.DepositJPY.Sub(depositShare)
		p.TransferredValueJPY = p.TransferredValueJPY.Sub(transferredBasisShare)
		if p.AccruedInterestJPY.Add(p.AccruedBorrowJPY).IsPositive() {
			shareI := p.AccruedInterestJPY.Mul(qty).Div(p.Quantity.Add(qty))
			shareB := p.AccruedBorrowJPY.Mul(qty).Div(p.Quantity.Add(qty))
			p.AccruedInterestJPY = p.AccruedInterestJPY.Sub(shareI)
			p.AccruedBorrowJPY = p.AccruedBorrowJPY.Sub(shareB)
		}
		if p.Quantity.IsZero() {
			if err := s.Store.CloseMarginPositionTx(ctx, tx, &p, price, fxMid, realizedJPY, "ORDER"); err != nil {
				return storage.Fill{}, err
			}
		} else {
			p.RealizedPNLJPY = p.RealizedPNLJPY.Add(realizedJPY)
			if err := s.Store.UpdateMarginPositionTx(ctx, tx, p); err != nil {
				return storage.Fill{}, err
			}
		}
		settledJPY = cashDelta
		f.SettledAmount = cashDelta.String()
		f.SettlementCurrency = money.JPY
	default:
		return storage.Fill{}, storage.Err("VALIDATION", "unsupported order combination", 400)
	}
	f.SettledAmountJPY = settledJPY
	f.MarginPositionID = fillPositionID
	if err := s.Store.InsertFillTx(ctx, tx, &f); err != nil {
		return storage.Fill{}, err
	}
	if newPositionID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET origin_position_id=id,lot_id=id,open_order_id=?,open_fill_id=? WHERE id=?`,
			o.ID, f.ID, newPositionID); err != nil {
			return storage.Fill{}, err
		}
	}
	prev := o.Status
	o.Status = trading.Filled
	o.FilledQuantity = qty
	o.ReservedCashAmount, o.ReservedQuantity = decimal.Zero, decimal.Zero
	if err := s.Store.UpdateOrderTx(ctx, tx, o, "FILLED", determination); err != nil {
		return storage.Fill{}, err
	}
	if err := s.Store.ReleaseReservationsTx(ctx, tx, o.ID, string(prev)); err != nil {
		return storage.Fill{}, err
	}
	if o.OCOGroup != "" && o.Effect == rules.Close {
		if err := s.cancelOCOGroupTx(ctx, tx, o.OCOGroup, o.ID, "OCO sibling filled"); err != nil {
			return storage.Fill{}, err
		}
	}
	if newPositionID != "" {
		children, _ := s.Store.Children(ctx, tx, o.ID)
		for i := range children {
			children[i].MarginPositionID = newPositionID
			_, _ = tx.ExecContext(ctx, `UPDATE orders SET margin_position_id=? WHERE id=?`, newPositionID, children[i].ID)
		}
	}
	if err := s.activateChildrenTx(ctx, tx, o); err != nil {
		return storage.Fill{}, err
	}
	if eq, _, eerr := s.Store.EquityTx(ctx, tx, o.AccountID); eerr == nil && eq.IsNegative() {
		_ = s.Store.SetNegativeEquityTx(ctx, tx, o.AccountID, eq.Abs())
	}
	_ = s.Store.BumpAccountVersion(ctx, tx, o.AccountID)
	return f, nil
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

// EvaluateQuote processes a newly received observation. It intentionally uses
// only orders open at that observation; it never seeks historical bars to
// backfill a fill except for the explicit OCO ambiguity policy.
func (s *Service) EvaluateQuote(ctx context.Context, instrumentID string, q storage.Quote) error {
	orders, err := s.Store.OpenOrdersForInstrument(ctx, instrumentID)
	if err != nil {
		return err
	}
	if len(orders) == 0 {
		return s.evaluateAlerts(ctx, instrumentID, q)
	}
	groups := map[string][]storage.Order{}
	singles := []storage.Order{}
	for _, o := range orders {
		if o.OCOGroup != "" {
			groups[o.OCOGroup] = append(groups[o.OCOGroup], o)
		} else {
			singles = append(singles, o)
		}
	}
	open, _, _, _ := s.Rules.SessionAt(orders[0].Market, s.now())
	for _, o := range singles {
		if !open {
			continue
		}
		if o.Status == trading.Pending && o.ParentID == "" && o.ExpiresAt != nil {
			// A reserved order is activated by the next session open job; the
			// first live observation of that session can also activate it.
			o.Status = trading.Active
			o.ActivatedAt = ptrTime(s.now())
		}
		if o.ParentID != "" {
			parent, err := s.Store.Order(ctx, o.ParentID)
			if err != nil || parent.Status != trading.Filled {
				continue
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
	}
	for group := range groups {
		forced := ""
		if len(groups[group]) >= 2 {
			if leg, why := s.resolveOCOBeforeTx(ctx, groups[group], q); leg != "" {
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
	}
	return s.evaluateAlerts(ctx, instrumentID, q)
}

func ptrTime(t time.Time) *time.Time { return &t }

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
			parent, _ := s.Store.OrderTx(ctx, tx, o.ParentID)
			parentOK = parent.Status == trading.Filled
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
		hi, lo := dec(b.High), dec(b.Low)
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

func (s *Service) evaluateAlerts(ctx context.Context, instrumentID string, q storage.Quote) error {
	alerts, err := s.Store.ActiveAlertsForInstrument(ctx, instrumentID)
	if err != nil {
		return err
	}
	for _, a := range alerts {
		hit := (a.Condition == "ABOVE" && q.Price.GreaterThanOrEqual(a.Price)) || (a.Condition == "BELOW" && q.Price.LessThanOrEqual(a.Price))
		if !hit {
			continue
		}
		if err := s.Store.TriggerAlert(ctx, a.ID, q.Price.String()); err != nil {
			return err
		}
		s.Store.CreateNotificationDedup(ctx, a.UserID, "PRICE_ALERT", "価格アラート", fmt.Sprintf("%s（%s）が %s に到達しました", s.instrumentLabel(ctx, instrumentID, a.Symbol), a.Symbol, displayPrice(q.Price, q.Currency)),
			map[string]any{"instrumentId": instrumentID, "price": q.Price.String(), "alertId": a.ID}, "alert:"+a.ID)
	}
	return nil
}

func (s *Service) CancelOrder(ctx context.Context, userID, orderID string) (storage.Order, error) {
	o, err := s.Store.OrderOwned(ctx, userID, orderID)
	if err != nil {
		return storage.Order{}, storage.Err("ORDER_NOT_FOUND", "注文が見つかりません", 404)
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
		children, _ := s.Store.Children(ctx, tx, fresh.ID)
		for i := range children {
			pv := children[i].Status
			children[i].Status = trading.Cancelled
			_ = s.Store.UpdateOrderTx(ctx, tx, &children[i], "CANCELLED", "parent cancelled")
			_ = s.Store.ReleaseReservationsTx(ctx, tx, children[i].ID, string(pv))
		}
		if fresh.OCOGroup != "" {
			_ = s.cancelOCOGroupTx(ctx, tx, fresh.OCOGroup, fresh.ID, "OCO sibling cancelled")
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
		return nil, "", storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
	}
	return s.Store.ListOrdersPage(ctx, accountID, statuses, limit, beforeID)
}

func (s *Service) Order(ctx context.Context, userID, orderID string) (storage.Order, []storage.Fill, error) {
	o, err := s.Store.OrderOwned(ctx, userID, orderID)
	if err != nil {
		return storage.Order{}, nil, storage.Err("ORDER_NOT_FOUND", "注文が見つかりません", 404)
	}
	fills, err := s.Store.Fills(ctx, o.AccountID, o.ID, 50)
	return o, fills, err
}

// SellRemainder sells only the fractional part of a spot holding. It is
// available after any mode change and does not require easy mode.
func (s *Service) SellRemainder(ctx context.Context, userID, accountID, instrumentID, memo string) (storage.Order, storage.Fill, error) {
	return s.SellRemainderCommand(ctx, userID, accountID, instrumentID, memo, "", "", 0)
}

// SellRemainderCommand executes the confirmed estimate snapshot. When quantity,
// price or expectedVersion are supplied they must still match the current
// holding/quote/account version inside this transaction boundary.
func (s *Service) SellRemainderCommand(ctx context.Context, userID, accountID, instrumentID, memo, quantity, price string, expectedVersion int) (storage.Order, storage.Fill, error) {
	return s.sellRemainder(ctx, userID, accountID, instrumentID, memo, quantity, price, expectedVersion, nil)
}

func (s *Service) SellRemainderWithKey(ctx context.Context, userID, accountID, instrumentID, memo, quantity, price string, expectedVersion int, meta IdemMeta) (storage.Order, storage.Fill, error) {
	return s.sellRemainder(ctx, userID, accountID, instrumentID, memo, quantity, price, expectedVersion, &meta)
}

func (s *Service) sellRemainder(ctx context.Context, userID, accountID, instrumentID, memo, quantity, price string, expectedVersion int, meta *IdemMeta) (storage.Order, storage.Fill, error) {
	if meta != nil {
		if rec, ok, err := s.Store.Idempotency(ctx, userID, meta.Key); err != nil {
			return storage.Order{}, storage.Fill{}, err
		} else if ok {
			if rec.RequestHash != meta.Hash {
				return storage.Order{}, storage.Fill{}, storage.Err("IDEMPOTENCY_CONFLICT", "same key with different request", 409)
			}
			var cached struct {
				Order storage.Order `json:"order"`
				Fill  storage.Fill  `json:"fill"`
			}
			if err := json.Unmarshal([]byte(rec.ResponseBody), &cached); err != nil {
				return storage.Order{}, storage.Fill{}, err
			}
			return cached.Order, cached.Fill, nil
		}
	}
	acc, err := s.Store.AccountOwned(ctx, userID, accountID)
	if err != nil {
		return storage.Order{}, storage.Fill{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
	}
	if expectedVersion > 0 && acc.Version != expectedVersion {
		return storage.Order{}, storage.Fill{}, storage.Err("VERSION_CONFLICT", "口座が更新されています。再確認してください", 409)
	}
	hs, err := s.Store.Holdings(ctx, accountID)
	if err != nil {
		return storage.Order{}, storage.Fill{}, err
	}
	var h *storage.Holding
	for i := range hs {
		if hs[i].InstrumentID == instrumentID {
			h = &hs[i]
		}
	}
	if h == nil {
		return storage.Order{}, storage.Fill{}, storage.Err("NO_POSITION", "保有がありません", 404)
	}
	frac := h.Quantity.Sub(h.Quantity.Truncate(0))
	if !frac.IsPositive() {
		return storage.Order{}, storage.Fill{}, storage.Err("NO_REMAINDER", "端株はありません", 409)
	}
	if quantity != "" {
		q := dec(quantity)
		if !q.IsPositive() || !q.Equal(frac) {
			return storage.Order{}, storage.Fill{}, storage.Err("QUANTITY_CHANGED", "端株数量が変わりました。再確認してください", 409)
		}
		frac = q
	}
	quote, err := s.latestQuote(ctx, instrumentID)
	if err != nil {
		return storage.Order{}, storage.Fill{}, err
	}
	if price != "" && !dec(price).Equal(quote.Price) {
		return storage.Order{}, storage.Fill{}, storage.Err("PRICE_CHANGED", "価格が変わりました。再確認してください", 409)
	}
	fx, ferr := s.fxRate(ctx)
	if ferr != nil {
		if h.Currency == money.USD {
			return storage.Order{}, storage.Fill{}, ferr
		}
		fx = decimal.NewFromInt(1)
	}
	instr, _ := s.Store.Instrument(ctx, instrumentID)
	amountJPY := frac.Mul(quote.Price)
	if h.Currency == money.USD {
		amountJPY = amountJPY.Mul(fx)
	}
	mr := s.Rules.ByMarket(instr.Market)
	req := trading.Request{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol, Market: instr.Market,
		Currency: instr.Currency, Side: trading.Sell, Product: rules.Cash, Effect: rules.Close, Type: trading.Market,
		Quantity: frac, AmountJPY: amountJPY.Round(0), Mode: rules.Easy, SettlementCurrency: money.JPY}
	est, err := trading.EstimateOrder(trading.EstimateInput{Request: req, Price: quote.Price, FX: fx, FeePolicy: s.Rules.Fees,
		MarginTerms: mr.Margin, AvailableCash: money.Zero(money.JPY), AvailableQuantity: frac, IsEasy: true, MarketOpen: true})
	if err != nil || !est.CanSubmit {
		return storage.Order{}, storage.Fill{}, storage.Err("ORDER_NOT_SUBMITTABLE", "端株を売却できませんでした", 409)
	}
	now := s.now()
	o := storage.Order{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol, Name: instr.Name, Market: instr.Market,
		Currency: instr.Currency, Side: trading.Sell, Product: rules.Cash, Effect: rules.Close, Type: trading.Market, Quantity: est.Quantity,
		Status: trading.Active, TIF: trading.Day, Mode: acc.Mode, SettlementCurrency: money.JPY, Memo: trading.TrimMemo(memo),
		RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version, CreatedAt: now, AcceptedAt: now}
	var f storage.Fill
	replayed := false
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			if rec, ok, err := s.Store.IdempotencyTx(ctx, tx, userID, meta.Key); err != nil {
				return err
			} else if ok {
				if rec.RequestHash != meta.Hash {
					return storage.Err("IDEMPOTENCY_CONFLICT", "same key with different request", 409)
				}
				var cached struct {
					Order storage.Order `json:"order"`
					Fill  storage.Fill  `json:"fill"`
				}
				if err := json.Unmarshal([]byte(rec.ResponseBody), &cached); err != nil {
					return err
				}
				o, f = cached.Order, cached.Fill
				replayed = true
				return nil
			}
		}
		// The snapshot was validated before the transaction for a fast error,
		// but admission must be re-proven here: a concurrent buy/transfer/sell
		// can commit between the pre-check and this transaction.
		txAcc, err := s.Store.AccountOwnedTx(ctx, tx, userID, accountID)
		if err != nil {
			return storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		if expectedVersion > 0 && txAcc.Version != expectedVersion {
			return storage.Err("VERSION_CONFLICT", "口座が更新されています。再確認してください", 409)
		}
		txHoldings, err := s.Store.HoldingsTx(ctx, tx, accountID)
		if err != nil {
			return err
		}
		var txHolding *storage.Holding
		for i := range txHoldings {
			if txHoldings[i].InstrumentID == instrumentID {
				txHolding = &txHoldings[i]
			}
		}
		if txHolding == nil {
			return storage.Err("NO_POSITION", "保有がありません", 404)
		}
		txRemainder := txHolding.Quantity.Sub(txHolding.Quantity.Truncate(0))
		if !txRemainder.Equal(frac) || !txRemainder.IsPositive() {
			return storage.Err("QUANTITY_CHANGED", "端株数量が変わりました。再確認してください", 409)
		}
		txQuote, err := s.Store.QuoteTx(ctx, tx, instrumentID)
		if err != nil {
			return storage.Err("QUOTE_UNAVAILABLE", "価格を取得できません。再試行してください。", 503)
		}
		if txQuote.MarketTime.After(s.now().Add(storage.MaxQuoteClockSkew)) {
			return storage.Err("QUOTE_UNAVAILABLE", "価格時刻が不正です。価格を更新してください。", 503)
		}
		if !txQuote.Price.Equal(quote.Price) {
			return storage.Err("PRICE_CHANGED", "価格が変わりました。再確認してください", 409)
		}
		if err := s.Store.InsertOrderTx(ctx, tx, &o); err != nil {
			return err
		}
		q := quote
		q.ReceivedAt = now
		fill, err := s.executeFillTx(ctx, tx, &o, q, "SELL_REMAINDER", q.Price)
		if err != nil {
			return err
		}
		f = fill
		if meta != nil {
			body, _ := json.Marshal(map[string]any{"order": o, "fill": fill})
			if err := s.Store.SaveIdempotencyTx(ctx, tx, userID, meta.Key, meta.Method, meta.Path, meta.Hash, 200, string(body)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return storage.Order{}, storage.Fill{}, err
	}
	if replayed {
		return o, f, nil
	}
	s.notifyExecution(ctx, f)
	return o, f, nil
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
	s.Store.CreateNotificationDedup(ctx, userID, "EXECUTION", title, body, map[string]any{"orderId": o.ID, "accountId": o.AccountID,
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

type SellRemainderEstimateView struct {
	AccountID       string   `json:"accountId"`
	InstrumentID    string   `json:"instrumentId"`
	Symbol          string   `json:"symbol"`
	Currency        string   `json:"currency"`
	Quantity        string   `json:"quantity"`
	Price           string   `json:"price"`
	PriceTime       string   `json:"priceTime"`
	PriceSource     string   `json:"priceSource"`
	AmountJPY       string   `json:"amountJpy"`
	FeesNative      string   `json:"feesNative"`
	FeesJPY         string   `json:"feesJpy"`
	ProceedsJPY     string   `json:"proceedsJpy"`
	ExpectedVersion int      `json:"expectedVersion"`
	CanSubmit       bool     `json:"canSubmit"`
	Reasons         []string `json:"reasons"`
}

func (s *Service) EstimateSellRemainder(ctx context.Context, userID, accountID, instrumentID string) (SellRemainderEstimateView, error) {
	acc, err := s.Store.AccountOwned(ctx, userID, accountID)
	if err != nil {
		return SellRemainderEstimateView{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
	}
	hs, err := s.Store.Holdings(ctx, accountID)
	if err != nil {
		return SellRemainderEstimateView{}, err
	}
	var h *storage.Holding
	for i := range hs {
		if hs[i].InstrumentID == instrumentID {
			h = &hs[i]
		}
	}
	if h == nil {
		return SellRemainderEstimateView{}, storage.Err("NO_POSITION", "保有がありません", 404)
	}
	frac := h.Quantity.Sub(h.Quantity.Truncate(0))
	if !frac.IsPositive() {
		return SellRemainderEstimateView{}, storage.Err("NO_REMAINDER", "端株はありません", 409)
	}
	quote, err := s.latestQuote(ctx, instrumentID)
	if err != nil {
		return SellRemainderEstimateView{}, err
	}
	fx, ferr := s.fxRate(ctx)
	if ferr != nil {
		if h.Currency == money.USD {
			return SellRemainderEstimateView{}, ferr
		}
		fx = decimal.NewFromInt(1)
	}
	instr, _ := s.Store.Instrument(ctx, instrumentID)
	amountJPY := frac.Mul(quote.Price)
	if h.Currency == money.USD {
		amountJPY = amountJPY.Mul(fx)
	}
	mr := s.Rules.ByMarket(instr.Market)
	req := trading.Request{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol, Market: instr.Market,
		Currency: instr.Currency, Side: trading.Sell, Product: rules.Cash, Effect: rules.Close, Type: trading.Market,
		Quantity: frac, AmountJPY: amountJPY.Round(0), Mode: rules.Easy, SettlementCurrency: money.JPY}
	est, err := trading.EstimateOrder(trading.EstimateInput{Request: req, Price: quote.Price, FX: fx, FeePolicy: s.Rules.Fees,
		MarginTerms: mr.Margin, AvailableCash: money.Zero(money.JPY), AvailableQuantity: frac, IsEasy: true, MarketOpen: true})
	if err != nil {
		return SellRemainderEstimateView{}, storage.Err("ORDER_NOT_SUBMITTABLE", "端株を売却できませんでした", 409)
	}
	nativeToJPY := decimal.NewFromInt(1)
	if instr.Currency == money.USD {
		nativeToJPY = est.FXRate
	}
	return SellRemainderEstimateView{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol,
		Currency: string(instr.Currency), Quantity: est.Quantity.String(), Price: est.Price.String(),
		PriceTime: quote.MarketTime.UTC().Format(time.RFC3339Nano), PriceSource: quote.Source, AmountJPY: est.GrossNative.Amount.Mul(nativeToJPY).Round(0).String(),
		FeesNative: est.FeesNative.Amount.String(), FeesJPY: est.FeesNative.Amount.Mul(nativeToJPY).Round(0).String(), ProceedsJPY: est.TotalJPY.Amount.Round(0).String(),
		ExpectedVersion: acc.Version, CanSubmit: est.CanSubmit, Reasons: est.Reasons}, nil
}
