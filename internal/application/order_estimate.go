package application

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// estimateContext is an order that passed every check, with the prices and
// balances it was checked against.
type estimateContext struct {
	account    storage.Account
	in         storage.Instrument
	quote      storage.Quote
	fx         decimal.Decimal
	estimate   trading.Estimate
	req        trading.Request
	marketOpen bool
	nextOpen   time.Time
	settle     money.Currency
	marginPos  *storage.MarginPosition
	n          orderNumbers
}

// orderTerms is what the user ordered, before looking at prices or balances.
type orderTerms struct {
	easy    bool // amount-based cash order, filled at once
	side    trading.Side
	product rules.Product
	effect  rules.Effect
	typ     trading.OrderType
	tif     trading.TIF
	settle  money.Currency
	bracket bool
	n       orderNumbers
}

func (t orderTerms) closesMargin() bool {
	return t.product == rules.Margin && t.effect == rules.Close
}

func (s *Service) buildEstimate(ctx context.Context, userID string, in OrderInput, easy bool) (estimateContext, error) {
	none := estimateContext{}
	acc, err := s.Store.AccountOwned(ctx, userID, in.AccountID)
	if err != nil {
		return none, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	if in.ExpectedVersion > 0 && acc.Version != in.ExpectedVersion {
		return none, storage.Err("VERSION_CONFLICT", "口座が更新されました。再読み込みしてください。", 409)
	}
	n, err := in.numbers()
	if err != nil {
		return none, err
	}
	instrument, err := s.instrument(ctx, in.InstrumentID)
	if err != nil {
		return none, err
	}
	terms, err := s.orderTerms(in, instrument, n, easy)
	if err != nil {
		return none, err
	}
	if err := checkOrderMode(acc, terms); err != nil {
		return none, err
	}
	quote, fx, err := s.orderPrices(ctx, instrument, terms)
	if err != nil {
		return none, err
	}
	var position *storage.MarginPosition
	if terms.closesMargin() {
		if position, err = s.positionToClose(ctx, acc, instrument, in, terms.side); err != nil {
			return none, err
		}
	}
	qty, err := s.orderQuantity(ctx, acc, instrument, terms, in.SellAll, position)
	if err != nil {
		return none, err
	}
	req := terms.request(acc, instrument, in, qty)
	if err := s.checkOrderRequest(req, in, terms, quote); err != nil {
		return none, err
	}
	funds, err := s.orderFunds(ctx, acc, instrument, terms, position)
	if err != nil {
		return none, err
	}
	// A stop is a trigger, not a fill price, so only a limit replaces the quote.
	price := quote.Price
	if terms.typ == trading.Limit && n.limitPrice.IsPositive() {
		price = n.limitPrice
	}
	if easy && terms.side == trading.Sell && in.SellAll {
		req.Quantity = funds.quantity
		req.AmountJPY = funds.quantity.Mul(price).Mul(fx).Round(0)
	}
	marketOpen, _, _, _ := s.Rules.SessionAt(instrument.Market, s.now())
	nextOpen, _ := s.Rules.NextOpen(instrument.Market, s.now())
	est, err := trading.EstimateOrder(trading.EstimateInput{Request: req, Price: price, FX: fx, FeePolicy: s.Rules.Fees,
		MarginTerms: s.Rules.ByMarket(instrument.Market).Margin, ExistingMarginDepositJPY: funds.marginDepositJPY,
		AvailableCash: funds.cash, AvailableQuantity: funds.quantity, IsEasy: easy, MarketOpen: marketOpen})
	if err != nil {
		return none, storage.Err("VALIDATION", err.Error(), 400)
	}
	if position != nil {
		// Costs up to now are not booked yet but the fill will take them.
		interest, borrow, err := s.Store.ProjectMarginAccrual(ctx, position.ID, s.now())
		if err != nil {
			return none, err
		}
		p := *position
		p.AccruedInterestJPY, p.AccruedBorrowJPY = p.AccruedInterestJPY.Add(interest), p.AccruedBorrowJPY.Add(borrow)
		rate := decimal.NewFromInt(1)
		if instrument.Currency == money.USD {
			rate = fx
		}
		est.TotalJPY = money.Money{Amount: closeMargin(p, est.Quantity, price, rate, est.FeesNative.Amount.Mul(rate).Round(4)).cashJPY, Currency: money.JPY}
	}
	return estimateContext{account: acc, in: instrument, quote: quote, fx: fx, estimate: est, req: req, marketOpen: marketOpen,
		nextOpen: nextOpen, settle: terms.settle, marginPos: position, n: n}, nil
}

func (s *Service) orderTerms(in OrderInput, instrument storage.Instrument, n orderNumbers, easy bool) (orderTerms, error) {
	none, t := orderTerms{}, orderTerms{easy: easy, n: n}
	var err error
	if t.side, err = parseSide(in.Side); err != nil {
		return none, err
	}
	if t.product, err = parseProduct(in.Product); err != nil {
		return none, err
	}
	if t.effect, err = parseEffect(in.Effect); err != nil {
		return none, err
	}
	t.typ = trading.OrderType(strings.ToUpper(strings.TrimSpace(in.Type)))
	if t.typ == "" || easy {
		t.typ = trading.Market
	}
	if !t.typ.Valid() {
		return none, storage.Err("VALIDATION", "unsupported order type", 400)
	}
	if easy {
		t.effect = rules.Open
		if t.side == trading.Sell {
			t.effect = rules.Close
		}
	}
	t.bracket = strings.TrimSpace(in.TakeProfitPrice) != "" || strings.TrimSpace(in.StopLossPrice) != ""
	if t.bracket && (easy || t.typ == trading.OCO || t.effect != rules.Open || (t.side == trading.Sell && t.product != rules.Margin)) {
		return none, storage.Err("VALIDATION", "この注文に利確・損切りは設定できません", 400)
	}
	for _, exit := range []struct{ label, price string }{
		{"利益確定", in.TakeProfitPrice}, {"損切り", in.StopLossPrice},
	} {
		if strings.TrimSpace(exit.price) == "" {
			continue
		}
		if _, err := money.PriceTick(string(instrument.Market), exit.price); err != nil {
			return none, storage.Err("INVALID_PRICE", exit.label+"の価格を確認してください", 400)
		}
	}
	t.tif = trading.TIF(strings.ToUpper(strings.TrimSpace(in.TIF)))
	if t.tif == "" {
		t.tif = trading.Day
	}
	if !t.tif.Valid() {
		return none, storage.Err("VALIDATION", "unsupported time in force", 400)
	}
	if !easy && t.tif == trading.GTD {
		expiry, err := time.Parse(time.RFC3339, in.ValidUntil)
		if err != nil || !expiry.After(s.now()) {
			return none, storage.Err("VALIDATION", "未来の期限を指定してください", 400)
		}
	}
	t.settle = money.Currency(strings.ToUpper(strings.TrimSpace(in.SettlementCurrency)))
	if !t.settle.Valid() {
		t.settle = money.JPY
	}
	if instrument.Currency == money.JPY && t.settle != money.JPY {
		return none, storage.Err("VALIDATION", "日本株は円で決済します", 400)
	}
	return t, nil
}

func checkOrderMode(acc storage.Account, t orderTerms) error {
	switch {
	case t.easy && acc.Mode != rules.Easy:
		return storage.Err("MODE_BLOCKED", "かんたん注文はかんたん口座でのみ利用できます", 409)
	case t.easy && t.product != rules.Cash:
		return storage.Err("MODE_BLOCKED", "かんたん注文は現物だけです", 409)
	case t.easy || acc.Mode != rules.Easy || t.closesMargin():
		return nil
	case t.product == rules.Margin:
		return storage.Err("MODE_BLOCKED", "かんたんでは新しい信用建玉を発注できません", 409)
	}
	return storage.Err("MODE_BLOCKED", "かんたんでは本格注文を発注できません。金額指定で注文してください。", 409)
}

// orderPrices reads the quote and the dollar rate. The rate is 1 when no rate
// is known and the order does not need one.
func (s *Service) orderPrices(ctx context.Context, instrument storage.Instrument, t orderTerms) (storage.Quote, decimal.Decimal, error) {
	quote, err := s.latestQuote(ctx, instrument.ID)
	if err != nil {
		return storage.Quote{}, decimal.Zero, err
	}
	if !quote.Price.IsPositive() {
		return storage.Quote{}, decimal.Zero, storage.Err("QUOTE_UNAVAILABLE", "有効な価格がありません", 503)
	}
	if t.product == rules.Margin && t.effect == rules.Open && t.side == trading.Sell {
		if err := s.Rules.ValidateShort(instrument.QuoteType, quote.Price); err != nil {
			return storage.Quote{}, decimal.Zero, storage.Err("SHORT_NOT_ELIGIBLE", "この銘柄はアプリの模擬空売り対象外です", 409)
		}
	}
	fx, err := s.fxRate(ctx)
	if err != nil {
		if instrument.Currency == money.USD || !storage.FXUnavailable(err) {
			return storage.Quote{}, decimal.Zero, err
		}
		fx = decimal.NewFromInt(1)
	}
	if t.easy && !s.easyQuoteEligible(quote, instrument.Market, s.now()) {
		return storage.Quote{}, decimal.Zero, s.staleEasyQuoteErr(503, instrument.Market)
	}
	return quote, fx, nil
}

// positionToClose finds the position an order closes. Without an id it must be
// the only open one of the instrument; it is never guessed.
func (s *Service) positionToClose(ctx context.Context, acc storage.Account, instrument storage.Instrument, in OrderInput, side trading.Side) (*storage.MarginPosition, error) {
	var p storage.MarginPosition
	if in.MarginPositionID == "" {
		positions, err := s.Store.MarginPositions(ctx, acc.ID, false)
		if err != nil {
			return nil, err
		}
		found := 0
		for _, candidate := range positions {
			if candidate.InstrumentID == instrument.ID {
				p = candidate
				found++
			}
		}
		if found != 1 {
			return nil, storage.Err("POSITION_REQUIRED", "返済する建玉を指定してください", 400)
		}
	} else {
		var err error
		if p, err = s.Store.MarginPosition(ctx, in.MarginPositionID); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return nil, err
		}
		if err != nil || p.AccountID != acc.ID || p.Status != "OPEN" || p.InstrumentID != instrument.ID {
			return nil, storage.Err("POSITION_NOT_FOUND", "建玉が見つかりません", 404)
		}
	}
	if (p.Side == "LONG" && side != trading.Sell) || (p.Side == "SHORT" && side != trading.Buy) {
		return nil, storage.Err("VALIDATION", "建玉と返済方向が一致しません", 400)
	}
	return &p, nil
}

// orderQuantity is the number of shares to order. It is zero for an amount-based
// order, whose quantity follows from the price.
func (s *Service) orderQuantity(ctx context.Context, acc storage.Account, instrument storage.Instrument, t orderTerms, all bool, position *storage.MarginPosition) (decimal.Decimal, error) {
	qty := t.n.quantity
	var err error
	switch sellsAll := all && t.side == trading.Sell; {
	case t.easy && sellsAll:
		// A corporate action can leave shares finer than an order may name.
		if qty, err = s.Store.AvailableHolding(ctx, acc.ID, instrument.ID); err != nil {
			return decimal.Zero, err
		}
		if !qty.IsPositive() {
			return decimal.Zero, storage.Err("NO_POSITION", "売却できる株がありません", 409)
		}
		return qty, validatePositionQuantity(qty)
	case t.easy && t.n.amountJPY.IsPositive():
		return decimal.Zero, nil
	case position != nil && all && !qty.IsPositive():
		qty, err = s.Store.AvailableMarginPosition(ctx, position.ID)
	case t.product == rules.Cash && t.effect == rules.Close && sellsAll && !qty.IsPositive():
		qty, err = s.Store.AvailableHolding(ctx, acc.ID, instrument.ID)
	}
	if err != nil {
		return decimal.Zero, err
	}
	if qty.IsPositive() {
		return qty, validateQuantity(instrument.Market, qty)
	}
	if position != nil {
		return decimal.Zero, storage.Err("VALIDATION", "返済数量を指定してください", 400)
	}
	return qty, nil
}

func (t orderTerms) request(acc storage.Account, instrument storage.Instrument, in OrderInput, qty decimal.Decimal) trading.Request {
	mode := rules.Full
	if t.easy {
		mode = rules.Easy
	}
	return trading.Request{AccountID: acc.ID, InstrumentID: instrument.ID, Symbol: instrument.LocalSymbol, Market: instrument.Market,
		Currency: instrument.Currency, Side: t.side, Product: t.product, Effect: t.effect, Type: t.typ, Quantity: qty, AmountJPY: t.n.amountJPY,
		TIF: t.tif, LimitPrice: t.n.limitPrice, StopPrice: t.n.stopPrice, TakeProfitPrice: t.n.takeProfit,
		StopLossPrice: t.n.stopLoss, SettlementCurrency: t.settle, Memo: trading.TrimMemo(in.Memo), Mode: mode,
		MarginPositionID: in.MarginPositionID}
}

func (s *Service) checkOrderRequest(req trading.Request, in OrderInput, t orderTerms, quote storage.Quote) error {
	validPrice := func(text string) error {
		_, err := money.PriceTick(string(req.Market), text)
		return err
	}
	switch t.typ {
	case trading.Limit, trading.Stop:
		text := in.LimitPrice
		if t.typ == trading.Stop {
			text = in.StopPrice
		}
		if err := validPrice(text); err != nil {
			return storage.Err("INVALID_PRICE", err.Error(), 400)
		}
	case trading.OCO:
		if t.effect != rules.Close {
			return storage.Err("VALIDATION", "OCOは決済・返済の注文で指定してください", 400)
		}
		if validPrice(in.LimitPrice) != nil || validPrice(in.StopPrice) != nil {
			return storage.Err("INVALID_PRICE", "OCOの指値・逆指値を確認してください", 400)
		}
		if err := validateExitPrices(quote.Price, t.side, req.LimitPrice, req.StopPrice); err != nil {
			return err
		}
	}
	if t.bracket {
		exitSide := trading.Buy
		if t.side == trading.Buy {
			exitSide = trading.Sell
		}
		if err := validateExitPrices(quote.Price, exitSide, req.TakeProfitPrice, req.StopLossPrice); err != nil {
			return err
		}
	}
	if err := trading.ValidateRequest(req, s.Rules.ByMarket(req.Market).LotSize, !t.easy); err != nil {
		return storage.Err("VALIDATION", err.Error(), 400)
	}
	return nil
}

// orderFunds is what the account can put into the order, read at one moment.
type orderFunds struct {
	cash                       money.Money
	quantity, marginDepositJPY decimal.Decimal
}

func (s *Service) orderFunds(ctx context.Context, acc storage.Account, instrument storage.Instrument, t orderTerms, position *storage.MarginPosition) (orderFunds, error) {
	// The settlement currency pays; cash is never converted without being asked.
	currency := t.settle
	if t.product == rules.Margin {
		currency = money.JPY
	}
	f := orderFunds{cash: money.Zero(currency)}
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if t.product == rules.Margin && t.effect == rules.Open {
			if f.marginDepositJPY, err = s.Store.MarginDepositTx(ctx, tx, acc.ID); err != nil {
				return err
			}
		}
		if f.cash.Amount, err = s.Store.AvailableCashTx(ctx, tx, acc.ID, currency); err != nil {
			return err
		}
		if position != nil {
			reserved, err := s.Store.ReservedPositionTx(ctx, tx, position.ID)
			f.quantity = position.Quantity.Sub(reserved)
			return err
		}
		if t.side == trading.Sell {
			f.quantity, err = s.Store.AvailableHoldingTx(ctx, tx, acc.ID, instrument.ID)
		}
		return err
	})
	return f, err
}
