package application

import (
	"context"
	"database/sql"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// marginClose is what closing part of a position pays. The estimate and the
// fill both come from closeMargin, so the user gets the amount they confirmed.
type marginClose struct {
	share                storage.MarginShare
	realizedJPY, cashJPY decimal.Decimal
}

func closeMargin(p storage.MarginPosition, qty, price, fx, feeJPY decimal.Decimal) marginClose {
	c := marginClose{share: p.Share(qty), realizedJPY: p.PNL(price, qty).Mul(fx)}
	c.share.DepositJPY, c.share.TransferredJPY = c.share.DepositJPY.Round(4), c.share.TransferredJPY.Round(4)
	c.cashJPY = c.share.DepositJPY.Add(c.realizedJPY).Sub(c.share.AccruedJPY().Round(4)).Sub(feeJPY).Round(0)
	return c
}

// fillTx is one execution inside its transaction. A failure at any step must
// roll back the caller's whole transaction.
type fillTx struct {
	s     *Service
	tx    *sql.Tx
	order *storage.Order
	in    storage.Instrument
	rs    rules.RuleSet
	mid   decimal.Decimal // yen per unit of the instrument's currency
	gross decimal.Decimal // before fees, in the instrument's currency
	fill  storage.Fill
}

// executeFillTx fills the whole order at price, or at the quote if price is zero.
func (s *Service) executeFillTx(ctx context.Context, tx *sql.Tx, o *storage.Order, q storage.Quote, determination string, price decimal.Decimal) (storage.Fill, error) {
	if price.IsZero() {
		price = q.Price
	}
	f, err := s.newFill(ctx, tx, o, q, determination, price)
	if err != nil {
		return storage.Fill{}, err
	}
	switch {
	case o.Product == rules.Cash && o.Side == trading.Buy:
		err = f.buyCash(ctx)
	case o.Product == rules.Cash && o.Side == trading.Sell:
		err = f.sellCash(ctx)
	case o.Product == rules.Margin && o.Effect == rules.Open:
		err = f.openMargin(ctx)
	case o.Product == rules.Margin && o.Effect == rules.Close:
		err = f.closeMargin(ctx)
	default:
		err = storage.Err("VALIDATION", "unsupported order combination", 400)
	}
	if err != nil {
		return storage.Fill{}, err
	}
	if err := f.finish(ctx); err != nil {
		return storage.Fill{}, err
	}
	return f.fill, nil
}

func (s *Service) newFill(ctx context.Context, tx *sql.Tx, o *storage.Order, q storage.Quote, determination string, price decimal.Decimal) (*fillTx, error) {
	if !o.Quantity.IsPositive() {
		return nil, storage.Err("VALIDATION", "数量が0です", 400)
	}
	f := &fillTx{s: s, tx: tx, order: o, mid: decimal.NewFromInt(1)}
	var err error
	if f.in, err = s.Store.InstrumentTx(ctx, tx, o.InstrumentID); err != nil {
		return nil, err
	}
	if f.rs, err = s.ruleForTx(ctx, tx, o.RuleVersion); err != nil {
		return nil, storage.NotFoundAs(err, storage.Err("RULE_VERSION_UNAVAILABLE", "注文のルール版を復元できません", 409))
	}
	if f.in.Currency == money.USD {
		if f.mid, err = s.Store.FXRateTx(ctx, tx); err != nil {
			return nil, err
		}
	}
	settle := o.SettlementCurrency
	if !settle.Valid() {
		settle = f.in.Currency
	}
	// The spread applies only where dollars are exchanged for the trade.
	fx := f.mid
	if f.in.Currency == money.USD && settle == money.JPY && o.Product != rules.Margin {
		if o.Side == trading.Buy {
			fx = f.rs.Fees.BuyUSD(f.mid)
		} else {
			fx = f.rs.Fees.SellUSD(f.mid)
		}
	}
	// Match EstimateOrder's native gross before fees and settlement conversion.
	f.gross = o.Quantity.Mul(price).Round(4)
	fee := f.rs.Fees.Compute(o.Market, o.Product, string(o.Side), money.Money{Amount: f.gross, Currency: f.in.Currency})
	f.fill = storage.Fill{OrderID: o.ID, AccountID: o.AccountID, InstrumentID: f.in.ID, Symbol: f.in.LocalSymbol, Side: o.Side, Product: o.Product,
		Effect: o.Effect, Quantity: o.Quantity, Price: price, Currency: f.in.Currency, FXRate: fx, FeeNative: fee.Total.Amount,
		FeeJPY: fee.Total.Amount.Mul(f.mid).Round(4), SECFeeNative: fee.SECFee.Amount, SettlementCurrency: settle,
		PriceBasis: q.PriceBasis, QuoteTime: q.ReceivedAt, MarketTime: q.MarketTime, Determination: determination, FilledAt: s.now()}
	if f.fill.PriceBasis == "" {
		f.fill.PriceBasis = "TRADED"
	}
	return f, nil
}

func (f *fillTx) buyCash(ctx context.Context) error {
	cost := f.settleCash(f.gross.Add(f.fill.FeeNative))
	if err := f.requireCash(ctx, f.fill.SettlementCurrency, cost, "他の注文の拘束を除くと約定資金が不足しています"); err != nil {
		return err
	}
	if err := f.addCash(ctx, f.fill.SettlementCurrency, cost.Neg(), "TRADE_BUY"); err != nil {
		return err
	}
	_, _, err := f.s.Store.BuyHoldingTx(ctx, f.tx, f.order.AccountID, f.in, f.fill.Quantity, f.fill.Price, f.fill.FeeNative, f.order.ID)
	return err
}

func (f *fillTx) sellCash(ctx context.Context) error {
	proceeds := f.settleCash(f.gross.Sub(f.fill.FeeNative))
	held, err := f.s.Store.HoldingQuantityTx(ctx, f.tx, f.order.AccountID, f.in.ID)
	if err != nil {
		return err
	}
	reserved, err := f.s.Store.ReservedSharesOtherGroupTx(ctx, f.tx, f.order.AccountID, f.in.ID, f.order.ID, f.order.OCOGroup)
	if err != nil {
		return err
	}
	if held.Sub(reserved).LessThan(f.fill.Quantity) {
		return storage.Err("INSUFFICIENT_POSITION_AT_FILL", "他の注文の拘束を除くと売却可能数が不足しています", 409)
	}
	if _, err := f.s.Store.SellHoldingTx(ctx, f.tx, f.order.AccountID, f.in, f.fill.Quantity, f.fill.Price, f.fill.FeeNative, f.order.ID); err != nil {
		return err
	}
	return f.addCash(ctx, f.fill.SettlementCurrency, proceeds, "TRADE_SELL")
}

// settleCash converts the amount of a cash trade to the settlement currency and
// records it on the fill.
func (f *fillTx) settleCash(native decimal.Decimal) decimal.Decimal {
	settle := f.fill.SettlementCurrency
	amount, jpyRate := native, f.mid
	if settle == money.JPY {
		amount, jpyRate = native.Mul(f.fill.FXRate), decimal.NewFromInt(1)
	}
	amount = amount.Round(settle.Scale())
	f.fill.SettledAmount = amount.String()
	f.fill.SettledAmountJPY = amount.Mul(jpyRate).Round(0)
	return amount
}

func (f *fillTx) openMargin(ctx context.Context) error {
	terms := f.rs.ByMarket(f.order.Market).Margin
	notionalJPY := f.gross.Mul(f.mid)
	deposit := notionalJPY.Mul(terms.InitialRate).Round(0)
	existing, err := f.s.Store.MarginDepositTx(ctx, f.tx, f.order.AccountID)
	if err != nil {
		return err
	}
	if existing.Add(deposit).LessThan(terms.MinimumDepositJPY) {
		deposit = terms.MinimumDepositJPY.Sub(existing)
	}
	required := deposit.Add(f.fill.FeeJPY).Round(0)
	if err := f.requireCash(ctx, money.JPY, required, "他の拘束を除くと信用保証金が不足しています"); err != nil {
		return err
	}
	if err := f.addCash(ctx, money.JPY, required.Neg(), "MARGIN_OPEN"); err != nil {
		return err
	}
	side := "LONG"
	if f.order.Side == trading.Sell {
		side = "SHORT"
	}
	p := storage.MarginPosition{AccountID: f.order.AccountID, InstrumentID: f.in.ID, Symbol: f.in.LocalSymbol, Name: f.in.Name, Market: f.in.Market,
		Currency: f.in.Currency, Side: side, Quantity: f.fill.Quantity, EntryPrice: f.fill.Price, FXRateOpen: f.mid, DepositJPY: deposit,
		OpenedAt: f.fill.FilledAt, OriginalOpenedAt: f.fill.FilledAt}
	if err := f.s.Store.CreateMarginPositionTx(ctx, f.tx, &p, f.rs.ID, f.rs.Version); err != nil {
		return err
	}
	f.fill.MarginPositionID = p.ID
	f.fill.SettledAmountJPY = notionalJPY.Round(0)
	return nil
}

func (f *fillTx) closeMargin(ctx context.Context) error {
	p, err := f.s.positionForOrderTx(ctx, f.tx, f.order)
	if err != nil {
		return err
	}
	if p, err = f.s.Store.AccrueMarginPositionAsOfTx(ctx, f.tx, p.ID, f.fill.FilledAt); err != nil {
		return err
	}
	reserved, err := f.s.Store.ReservedPositionOtherGroupTx(ctx, f.tx, p.ID, f.order.ID, f.order.OCOGroup)
	if err != nil {
		return err
	}
	if p.Quantity.Sub(reserved).LessThan(f.fill.Quantity) {
		return storage.Err("INSUFFICIENT_POSITION_AT_FILL", "他の返済注文の拘束を除くと建玉が不足しています", 409)
	}
	c := closeMargin(p, f.fill.Quantity, f.fill.Price, f.mid, f.fill.FeeJPY)
	if err := f.addCash(ctx, money.JPY, c.cashJPY, "MARGIN_CLOSE"); err != nil {
		return err
	}
	p.Quantity = p.Quantity.Sub(f.fill.Quantity)
	p.DepositJPY = p.DepositJPY.Sub(c.share.DepositJPY)
	p.TransferredValueJPY = p.TransferredValueJPY.Sub(c.share.TransferredJPY)
	p.AccruedInterestJPY = p.AccruedInterestJPY.Sub(c.share.InterestJPY)
	p.AccruedBorrowJPY = p.AccruedBorrowJPY.Sub(c.share.BorrowJPY)
	f.fill.MarginPositionID = p.ID
	f.fill.SettledAmount, f.fill.SettledAmountJPY, f.fill.SettlementCurrency = c.cashJPY.String(), c.cashJPY, money.JPY
	if p.Quantity.IsZero() {
		return f.s.Store.CloseMarginPositionTx(ctx, f.tx, &p, f.fill.Price, f.mid, c.realizedJPY, "ORDER")
	}
	p.RealizedPNLJPY = p.RealizedPNLJPY.Add(c.realizedJPY)
	return f.s.Store.UpdateMarginPositionTx(ctx, f.tx, p)
}

// requireCash refuses the fill if cash not reserved by other orders is short.
func (f *fillTx) requireCash(ctx context.Context, currency money.Currency, amount decimal.Decimal, message string) error {
	cash, err := f.s.Store.CashTx(ctx, f.tx, f.order.AccountID, currency)
	if err != nil {
		return err
	}
	reserved, err := f.s.Store.ReservedCashOtherTx(ctx, f.tx, f.order.AccountID, currency, f.order.ID)
	if err != nil {
		return err
	}
	if cash.Sub(reserved).LessThan(amount) {
		return storage.Err("INSUFFICIENT_CASH_AT_FILL", message, 409)
	}
	return nil
}

func (f *fillTx) addCash(ctx context.Context, currency money.Currency, amount decimal.Decimal, kind string) error {
	return f.s.Store.AddCashTx(ctx, f.tx, f.order.AccountID, currency, amount, kind, f.order.ID)
}

// finish records the fill, closes the order and lets the orders that depend on
// it follow: an OCO sibling is cancelled, bracket exits become active.
func (f *fillTx) finish(ctx context.Context) error {
	s, tx, o := f.s, f.tx, f.order
	if err := s.Store.InsertFillTx(ctx, tx, &f.fill); err != nil {
		return err
	}
	opened := o.Product == rules.Margin && o.Effect == rules.Open
	if opened {
		if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET origin_position_id=id,lot_id=id,open_order_id=?,open_fill_id=? WHERE id=?`,
			o.ID, f.fill.ID, f.fill.MarginPositionID); err != nil {
			return err
		}
	}
	previous := o.Status
	o.Status, o.FilledQuantity = trading.Filled, f.fill.Quantity
	o.ReservedCashAmount, o.ReservedQuantity = decimal.Zero, decimal.Zero
	if err := s.Store.UpdateOrderTx(ctx, tx, o, "FILLED", f.fill.Determination); err != nil {
		return err
	}
	if err := s.Store.ReleaseReservationsTx(ctx, tx, o.ID, string(previous)); err != nil {
		return err
	}
	if o.OCOGroup != "" && o.Effect == rules.Close {
		if err := s.cancelOCOGroupTx(ctx, tx, o.OCOGroup, o.ID, "OCO sibling filled"); err != nil {
			return err
		}
	}
	if opened {
		// Exits must point at the position they protect before they activate.
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET margin_position_id=? WHERE parent_id=? AND status IN ('PENDING','ACTIVE')`, f.fill.MarginPositionID, o.ID); err != nil {
			return err
		}
	}
	if err := s.activateChildrenTx(ctx, tx, o); err != nil {
		return err
	}
	equity, err := s.Store.EquityTx(ctx, tx, o.AccountID)
	if err != nil {
		return err
	}
	if equity.Known && equity.JPY.IsNegative() {
		if err := s.Store.SetNegativeEquityTx(ctx, tx, o.AccountID, equity.JPY.Abs()); err != nil {
			return err
		}
	}
	return s.Store.BumpAccountVersion(ctx, tx, o.AccountID)
}
