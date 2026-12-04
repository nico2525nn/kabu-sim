package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

type OrderInput struct {
	AccountID          string `json:"accountId"`
	InstrumentID       string `json:"instrumentId"`
	Side               string `json:"side"`
	Product            string `json:"product"`
	Effect             string `json:"effect"`
	Type               string `json:"type"`
	TIF                string `json:"tif"`
	Quantity           string `json:"quantity"`
	AmountJPY          string `json:"amountJpy"`
	LimitPrice         string `json:"limitPrice"`
	StopPrice          string `json:"stopPrice"`
	TakeProfitPrice    string `json:"takeProfitPrice"`
	StopLossPrice      string `json:"stopLossPrice"`
	SettlementCurrency string `json:"settlementCurrency"`
	MarginPositionID   string `json:"marginPositionId"`
	Memo               string `json:"memo"`
	ValidUntil         string `json:"validUntil"`
	SellAll            bool   `json:"sellAll"`
	ExpectedVersion    int    `json:"expectedVersion"`
	// ExpectedPrice/ExpectedFXRate are the price and settlement FX rate the user
	// confirmed for an easy order. Easy orders fill at the displayed price,
	// so a different price at submit time must be re-confirmed, not filled.
	ExpectedPrice  string `json:"expectedPrice,omitempty"`
	ExpectedFXRate string `json:"expectedFxRate,omitempty"`
}

type OrderEstimate struct {
	AccountID           string   `json:"accountId"`
	InstrumentID        string   `json:"instrumentId"`
	Symbol              string   `json:"symbol"`
	Name                string   `json:"name"`
	Market              string   `json:"market"`
	Currency            string   `json:"currency"`
	Mode                string   `json:"mode"`
	Side                string   `json:"side"`
	Product             string   `json:"product"`
	Effect              string   `json:"effect"`
	Type                string   `json:"type"`
	Quantity            string   `json:"quantity"`
	AmountJPY           string   `json:"amountJpy,omitempty"`
	Price               string   `json:"price"`
	PriceTime           string   `json:"priceTime,omitempty"`
	PriceSource         string   `json:"priceSource"`
	FXRate              string   `json:"fxRate,omitempty"`
	GrossNative         string   `json:"grossNative"`
	CommissionNative    string   `json:"commissionNative"`
	SECFeeNative        string   `json:"secFeeNative"`
	FeesNative          string   `json:"feesNative"`
	TotalNative         string   `json:"totalNative"`
	TotalJPY            string   `json:"totalJpy"`
	RequiredCash        string   `json:"requiredCash"`
	ReservationCurrency string   `json:"reservationCurrency"`
	MarginDepositJPY    string   `json:"marginDepositJpy,omitempty"`
	AvailableCash       string   `json:"availableCash"`
	AvailableQuantity   string   `json:"availableQuantity"`
	SettlementCurrency  string   `json:"settlementCurrency"`
	CanSubmit           bool     `json:"canSubmit"`
	Reasons             []string `json:"reasons"`
	Policy              string   `json:"policy"`
	MarketOpen          bool     `json:"marketOpen"`
	NextOpen            string   `json:"nextOpen,omitempty"`
	TakeProfitPrice     string   `json:"takeProfitPrice,omitempty"`
	StopLossPrice       string   `json:"stopLossPrice,omitempty"`
	OCO                 bool     `json:"oco"`
	Bracket             bool     `json:"bracket"`
}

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
}

func parseSide(s string) (trading.Side, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "BUY" || s == "SELL" {
		return trading.Side(s), nil
	}
	return "", storage.Err("VALIDATION", "side must be BUY or SELL", 400)
}

func parseProduct(s string) (rules.Product, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		s = "CASH"
	}
	if s == "CASH" || s == "MARGIN" {
		return rules.Product(s), nil
	}
	return "", storage.Err("VALIDATION", "product must be CASH or MARGIN", 400)
}

func parseEffect(s string, product rules.Product) (rules.Effect, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		if product == rules.Margin {
			return rules.Open, nil
		}
		return rules.Open, nil
	}
	if s == "OPEN" || s == "CLOSE" {
		return rules.Effect(s), nil
	}
	return "", storage.Err("VALIDATION", "effect must be OPEN or CLOSE", 400)
}

func (s *Service) buildEstimate(ctx context.Context, userID string, in OrderInput, source string) (estimateContext, error) {
	acc, err := s.Store.AccountOwned(ctx, userID, in.AccountID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return estimateContext{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		return estimateContext{}, err
	}
	if in.ExpectedVersion > 0 && acc.Version != in.ExpectedVersion {
		return estimateContext{}, storage.Err("VERSION_CONFLICT", "口座が更新されました。再読み込みしてください。", 409)
	}
	instrument, err := s.instrument(ctx, in.InstrumentID)
	if err != nil {
		return estimateContext{}, err
	}
	side, err := parseSide(in.Side)
	if err != nil {
		return estimateContext{}, err
	}
	product, err := parseProduct(in.Product)
	if err != nil {
		return estimateContext{}, err
	}
	effect, err := parseEffect(in.Effect, product)
	if err != nil {
		return estimateContext{}, err
	}
	typ := trading.OrderType(strings.ToUpper(strings.TrimSpace(in.Type)))
	if typ == "" {
		typ = trading.Market
	}
	if source == "easy" {
		typ = trading.Market
	}
	if !typ.Valid() {
		return estimateContext{}, storage.Err("VALIDATION", "unsupported order type", 400)
	}
	hasBracket := strings.TrimSpace(in.TakeProfitPrice) != "" || strings.TrimSpace(in.StopLossPrice) != ""
	if hasBracket && (source == "easy" || typ == trading.OCO || effect != rules.Open || (side == trading.Sell && product != rules.Margin)) {
		return estimateContext{}, storage.Err("VALIDATION", "この注文に利確・損切りは設定できません", 400)
	}
	for _, exit := range []struct{ label, price string }{
		{"利益確定", in.TakeProfitPrice}, {"損切り", in.StopLossPrice},
	} {
		if strings.TrimSpace(exit.price) == "" {
			continue
		}
		if _, err := money.PriceTick(string(instrument.Market), exit.price); err != nil {
			return estimateContext{}, storage.Err("INVALID_PRICE", exit.label+"の価格を確認してください", 400)
		}
	}
	tif := trading.TIF(strings.ToUpper(strings.TrimSpace(in.TIF)))
	if tif == "" {
		tif = trading.Day
	}
	if !tif.Valid() {
		return estimateContext{}, storage.Err("VALIDATION", "unsupported time in force", 400)
	}
	if source != "easy" && tif == trading.GTD {
		expiry, err := time.Parse(time.RFC3339, in.ValidUntil)
		if err != nil || !expiry.After(s.now()) {
			return estimateContext{}, storage.Err("VALIDATION", "未来の期限を指定してください", 400)
		}
	}
	settle := money.Currency(strings.ToUpper(strings.TrimSpace(in.SettlementCurrency)))
	if !settle.Valid() {
		if instrument.Currency == money.USD {
			settle = money.JPY
		} else {
			settle = instrument.Currency
		}
	}
	if instrument.Currency == money.JPY && settle != money.JPY {
		return estimateContext{}, storage.Err("VALIDATION", "JP instruments settle in JPY", 400)
	}
	if source == "easy" && acc.Mode != rules.Easy {
		return estimateContext{}, storage.Err("MODE_BLOCKED", "かんたん注文はかんたん口座でのみ利用できます", 409)
	}
	if acc.Mode == rules.Easy && product == rules.Margin && effect == rules.Open {
		return estimateContext{}, storage.Err("MODE_BLOCKED", "かんたんでは新しい信用建玉を発注できません", 409)
	}
	if acc.Mode == rules.Easy && source != "easy" && !(product == rules.Margin && effect == rules.Close) {
		return estimateContext{}, storage.Err("MODE_BLOCKED", "かんたんでは本格注文を発注できません。金額指定で注文してください。", 409)
	}
	quote, err := s.latestQuote(ctx, instrument.ID)
	if err != nil {
		return estimateContext{}, err
	}
	if quote.Price.IsPositive() == false {
		return estimateContext{}, storage.Err("QUOTE_UNAVAILABLE", "有効な価格がありません", 503)
	}
	if product == rules.Margin && effect == rules.Open && side == trading.Sell {
		if err := s.Rules.ValidateShort(instrument.QuoteType, quote.Price); err != nil {
			return estimateContext{}, storage.Err("SHORT_NOT_ELIGIBLE", "この銘柄はアプリの模擬空売り対象外です", 409)
		}
	}
	fx, ferr := s.fxRate(ctx)
	if ferr != nil {
		if instrument.Currency == money.USD || settle == money.USD {
			return estimateContext{}, ferr
		}
		fx = decimal.NewFromInt(1)
	}
	price := quote.Price
	if source == "easy" && !s.easyQuoteEligible(quote, instrument.Market, s.now()) {
		return estimateContext{}, s.staleEasyQuoteErr(503, instrument.Market)
	}
	if typ == trading.Limit && dec(in.LimitPrice).IsPositive() {
		price = dec(in.LimitPrice)
	}
	if typ == trading.Stop && dec(in.StopPrice).IsPositive() {
		// Market estimate at current quote; stop is a trigger, not a fill price.
		price = quote.Price
	}
	qty := dec(in.Quantity)
	exactHoldingQuantity := false
	amountJPY := dec(in.AmountJPY)
	marketOpen, _, _, _ := s.Rules.SessionAt(instrument.Market, s.now())
	nextOpen, _ := s.Rules.NextOpen(instrument.Market, s.now())
	mr := s.Rules.ByMarket(instrument.Market)
	if typ == trading.Market || typ == trading.Stop {
		if _, err := money.PriceTick(string(instrument.Market), price.String()); err != nil && instrument.Market == rules.US {
			// Quotes can have more precision than a cent; order prices still
			// need a valid tick. Reject only explicit prices.
		}
	}
	// Full orders always need quantity; easy buys derive it from the amount.
	if source == "easy" && side == trading.Buy && amountJPY.IsPositive() {
		qty = decimal.Zero
	} else if source == "easy" && side == trading.Sell && in.SellAll {
		exactHoldingQuantity = true
		qty, err = s.Store.AvailableHolding(ctx, acc.ID, instrument.ID)
		if err != nil {
			return estimateContext{}, err
		}
		if !qty.IsPositive() {
			return estimateContext{}, storage.Err("NO_POSITION", "売却できる株がありません", 409)
		}
	} else if source == "easy" && side == trading.Sell && amountJPY.IsPositive() {
		qty = decimal.Zero
	}
	if source != "easy" && !qty.IsPositive() && product == rules.Cash && effect == rules.Close && side == trading.Sell && in.SellAll {
		qty, _ = s.Store.AvailableHolding(ctx, acc.ID, instrument.ID)
	}
	var marginPos *storage.MarginPosition
	if product == rules.Margin && effect == rules.Close {
		if in.MarginPositionID == "" {
			// A close order may target the only open position for this
			// instrument; ambiguity is rejected instead of guessing.
			positions, _ := s.Store.MarginPositions(ctx, acc.ID, false)
			var found []storage.MarginPosition
			for _, p := range positions {
				if p.InstrumentID == instrument.ID {
					found = append(found, p)
				}
			}
			if len(found) != 1 {
				return estimateContext{}, storage.Err("POSITION_REQUIRED", "返済する建玉を指定してください", 400)
			}
			marginPos = &found[0]
		} else {
			p, err := s.Store.MarginPosition(ctx, in.MarginPositionID)
			if err != nil || p.AccountID != acc.ID || p.Status != "OPEN" || p.InstrumentID != instrument.ID {
				return estimateContext{}, storage.Err("POSITION_NOT_FOUND", "建玉が見つかりません", 404)
			}
			marginPos = &p
		}
		if (marginPos.Side == "LONG" && side != trading.Sell) || (marginPos.Side == "SHORT" && side != trading.Buy) {
			return estimateContext{}, storage.Err("VALIDATION", "建玉と返済方向が一致しません", 400)
		}
		if !qty.IsPositive() && in.SellAll {
			qty, _ = s.Store.AvailableMarginPosition(ctx, marginPos.ID)
		}
		if !qty.IsPositive() {
			return estimateContext{}, storage.Err("VALIDATION", "返済数量を指定してください", 400)
		}
	}
	if qty.IsPositive() {
		validateErr := validatePositionQuantity(qty)
		if !exactHoldingQuantity {
			validateErr = validateQuantity(instrument.Market, qty)
		}
		if validateErr != nil {
			return estimateContext{}, validateErr
		}
	}
	if source != "easy" {
		if typ == trading.Limit {
			if _, err := money.PriceTick(string(instrument.Market), in.LimitPrice); err != nil {
				return estimateContext{}, storage.Err("INVALID_PRICE", err.Error(), 400)
			}
		}
		if typ == trading.Stop {
			if _, err := money.PriceTick(string(instrument.Market), in.StopPrice); err != nil {
				return estimateContext{}, storage.Err("INVALID_PRICE", err.Error(), 400)
			}
		}
	}
	reqMode := rules.Full
	if source == "easy" {
		reqMode = rules.Easy
	}
	req := trading.Request{AccountID: acc.ID, InstrumentID: instrument.ID, Symbol: instrument.LocalSymbol, Market: instrument.Market,
		Currency: instrument.Currency, Side: side, Product: product, Effect: effect, Type: typ, Quantity: qty, AmountJPY: amountJPY,
		TIF: tif, LimitPrice: dec(in.LimitPrice), StopPrice: dec(in.StopPrice), TakeProfitPrice: dec(in.TakeProfitPrice),
		StopLossPrice: dec(in.StopLossPrice), SettlementCurrency: settle, Memo: trading.TrimMemo(in.Memo), Mode: reqMode,
		MarginPositionID: in.MarginPositionID}
	if source == "easy" {
		req.Type = trading.Market
		req.Product = rules.Cash
		req.Effect = rules.Open
		if side == trading.Sell {
			req.Effect = rules.Close
		}
	}
	if source != "easy" && acc.Mode == rules.Easy && !(product == rules.Margin && effect == rules.Close) {
		return estimateContext{}, storage.Err("MODE_BLOCKED", "かんたんでは本格注文を発注できません。金額指定で注文してください。", 409)
	}
	if req.Type == trading.OCO {
		if req.Effect != rules.Close {
			return estimateContext{}, storage.Err("VALIDATION", "OCOは決済・返済の注文で指定してください", 400)
		}
		for _, price := range []string{in.LimitPrice, in.StopPrice} {
			if _, err := money.PriceTick(string(instrument.Market), price); err != nil {
				return estimateContext{}, storage.Err("INVALID_PRICE", "OCOの指値・逆指値を確認してください", 400)
			}
		}
		if err := validateExitPrices(quote.Price, side, req.LimitPrice, req.StopPrice); err != nil {
			return estimateContext{}, err
		}
	}
	if hasBracket {
		exitSide := trading.Buy
		if side == trading.Buy {
			exitSide = trading.Sell
		}
		if err := validateExitPrices(quote.Price, exitSide, req.TakeProfitPrice, req.StopLossPrice); err != nil {
			return estimateContext{}, err
		}
	}
	if err := trading.ValidateRequest(req, mr.LotSize, source != "easy"); err != nil {
		return estimateContext{}, storage.Err("VALIDATION", err.Error(), 400)
	}
	cashCurrency := settle
	if product == rules.Margin {
		cashCurrency = money.JPY
	}
	availCash := money.Zero(cashCurrency)
	existingMarginDeposit := decimal.Zero
	availQty := decimal.Zero
	_ = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if product == rules.Margin && effect == rules.Open {
			existingMarginDeposit, _ = s.Store.MarginDepositTx(ctx, tx, acc.ID)
		}
		if cashCurrency == money.JPY {
			a, _ := s.Store.AvailableCashTx(ctx, tx, acc.ID, money.JPY)
			// USD cash is displayed but cannot settle a JPY order without an
			// explicit conversion; this app does not auto-convert cash unless
			// the order explicitly settles in JPY and the instrument is USD.
			availCash = money.Money{Amount: a, Currency: money.JPY}
		} else {
			a, _ := s.Store.AvailableCashTx(ctx, tx, acc.ID, cashCurrency)
			availCash = money.Money{Amount: a, Currency: cashCurrency}
		}
		if product == rules.Margin && marginPos != nil {
			reserved, _ := s.Store.ReservedPositionTx(ctx, tx, marginPos.ID)
			availQty = marginPos.Quantity.Sub(reserved)
		} else if side == trading.Sell {
			availQty, _ = s.Store.AvailableHoldingTx(ctx, tx, acc.ID, instrument.ID)
		}
		return nil
	})
	if source == "easy" && side == trading.Sell {
		availQty, _ = s.Store.AvailableHolding(ctx, acc.ID, instrument.ID)
	}
	if source == "easy" && side == trading.Sell && in.SellAll {
		req.Quantity = availQty
		qty = availQty
		amountJPY = qty.Mul(price).Mul(fx).Round(0)
		req.AmountJPY = amountJPY
	}
	// For US JPY-settled buys, available JPY is the relevant cash; for USD
	// settlement, USD cash is required.
	if instrument.Currency == money.USD && settle == money.JPY && product != rules.Margin {
		a, _ := s.Store.AvailableCash(ctx, acc.ID, money.JPY)
		availCash = money.Money{Amount: a, Currency: money.JPY}
	}
	est, err := trading.EstimateOrder(trading.EstimateInput{Request: req, Price: price, FX: fx, FeePolicy: s.Rules.Fees,
		MarginTerms: mr.Margin, ExistingMarginDepositJPY: existingMarginDeposit,
		AvailableCash: availCash, AvailableQuantity: availQty, IsEasy: source == "easy", MarketOpen: marketOpen})
	if err != nil {
		return estimateContext{}, storage.Err("VALIDATION", err.Error(), 400)
	}
	if product == rules.Margin && effect == rules.Close && marginPos != nil && est.Quantity.IsPositive() {
		// Show the same as-of settlement cash that executeFillTx will book.
		// Unbooked calendar-day financing is included before the position is
		// reduced; transfer preview uses the same projection.
		p := *marginPos
		if extraI, extraB, perr := s.Store.ProjectMarginAccrual(ctx, p.ID, s.now()); perr == nil {
			p.AccruedInterestJPY = p.AccruedInterestJPY.Add(extraI)
			p.AccruedBorrowJPY = p.AccruedBorrowJPY.Add(extraB)
		}
		if p.Quantity.IsPositive() {
			dep := p.DepositJPY.Mul(est.Quantity).Div(p.Quantity).Round(4)
			acc := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY).Mul(est.Quantity).Div(p.Quantity).Round(4)
			pnlNative := price.Sub(p.EntryPrice).Mul(est.Quantity)
			if p.Side == "SHORT" {
				pnlNative = p.EntryPrice.Sub(price).Mul(est.Quantity)
			}
			pnlRate := decimal.NewFromInt(1)
			feeJPY := est.FeesNative.Amount
			if instrument.Currency == money.USD {
				pnlRate = fx
				feeJPY = feeJPY.Mul(est.FXRate)
			}
			net := dep.Add(pnlNative.Mul(pnlRate)).Sub(acc).Sub(feeJPY).Round(0)
			est.TotalJPY = money.Money{Amount: net, Currency: money.JPY}
		}
	}
	return estimateContext{account: acc, in: instrument, quote: quote, fx: fx, estimate: est, req: req, marketOpen: marketOpen,
		nextOpen: nextOpen, settle: settle, marginPos: marginPos}, nil
}

func (s *Service) EstimateOrder(ctx context.Context, userID string, in OrderInput) (OrderEstimate, error) {
	source := "full"
	if strings.EqualFold(in.Type, "easy") || strings.EqualFold(in.Type, "EASY") {
		source = "easy"
	}
	ec, err := s.buildEstimate(ctx, userID, in, source)
	if err != nil {
		return OrderEstimate{}, err
	}
	return s.estimateView(ec, in), nil
}

func (s *Service) estimateView(ec estimateContext, in OrderInput) OrderEstimate {
	est := ec.estimate
	next := ""
	if !ec.nextOpen.IsZero() {
		next = ec.nextOpen.Format(time.RFC3339)
	}
	settle := ec.settle
	view := OrderEstimate{AccountID: ec.account.ID, InstrumentID: ec.in.ID, Symbol: ec.in.LocalSymbol, Name: ec.in.Name,
		Market: string(ec.in.Market), Currency: string(ec.in.Currency), Mode: string(ec.account.Mode), Side: string(ec.req.Side),
		Product: string(ec.req.Product), Effect: string(ec.req.Effect), Type: string(ec.req.Type), Quantity: est.Quantity.String(),
		AmountJPY: in.AmountJPY, Price: ec.estimate.Price.String(), PriceTime: ec.quote.MarketTime.Format(time.RFC3339),
		PriceSource: "QUOTE", FXRate: est.FXRate.String(), GrossNative: est.GrossNative.Amount.String(),
		CommissionNative: est.Commission.Amount.String(), SECFeeNative: est.SECFee.Amount.String(),
		FeesNative: est.FeesNative.Amount.String(), TotalNative: est.TotalNative.Amount.String(), TotalJPY: fmtJPY(est.TotalJPY.Amount),
		RequiredCash: est.RequiredCash.Amount.String(), ReservationCurrency: string(est.ReservationCurrency),
		MarginDepositJPY: fmtJPY(est.MarginDepositJPY.Amount), AvailableCash: est.AvailableCash.Amount.String(),
		AvailableQuantity: est.AvailableQuantity.String(), SettlementCurrency: string(settle), CanSubmit: est.CanSubmit,
		Reasons: est.Reasons, Policy: est.Policy, MarketOpen: ec.marketOpen, NextOpen: next,
		TakeProfitPrice: in.TakeProfitPrice, StopLossPrice: in.StopLossPrice,
		OCO: strings.EqualFold(in.Type, "OCO"), Bracket: dec(in.TakeProfitPrice).IsPositive() || dec(in.StopLossPrice).IsPositive()}
	if !ec.marketOpen && ec.req.Mode == rules.Full {
		view.Reasons = append(view.Reasons, "市場時間外のため、次の通常取引に予約されます。")
	}
	return view
}

// PlaceEasy executes an immediate amount-based cash order. It is deliberately
// separate from full orders: no limit/stop semantics, no margin opening.
type IdemMeta struct{ Key, Hash, Method, Path string }

func (s *Service) PlaceEasy(ctx context.Context, userID string, in OrderInput) (OrderEstimate, storage.Order, storage.Fill, error) {
	return s.placeEasy(ctx, userID, in, nil)
}

func (s *Service) PlaceEasyWithKey(ctx context.Context, userID string, in OrderInput, meta IdemMeta) (OrderEstimate, storage.Order, storage.Fill, error) {
	return s.placeEasy(ctx, userID, in, &meta)
}

func (s *Service) placeEasy(ctx context.Context, userID string, in OrderInput, meta *IdemMeta) (OrderEstimate, storage.Order, storage.Fill, error) {
	type receipt struct {
		Estimate OrderEstimate `json:"estimate"`
		Fill     storage.Fill  `json:"fill"`
		Order    storage.Order `json:"order"`
	}
	decodeReceipt := func(rec storage.IdempotencyRecord) (receipt, error) {
		if rec.RequestHash != meta.Hash {
			return receipt{}, storage.Err("IDEMPOTENCY_CONFLICT", "same key with different request", 409)
		}
		var cached receipt
		err := json.Unmarshal([]byte(rec.ResponseBody), &cached)
		return cached, err
	}
	if meta != nil {
		rec, found, err := s.Store.Idempotency(ctx, userID, meta.Key)
		if err != nil {
			return OrderEstimate{}, storage.Order{}, storage.Fill{}, err
		}
		if found {
			cached, err := decodeReceipt(rec)
			return cached.Estimate, cached.Order, cached.Fill, err
		}
	}
	in.Type = "easy"
	ec, err := s.buildEstimate(ctx, userID, in, "easy")
	if err != nil {
		var quoteErr *storage.AppError
		if errors.As(err, &quoteErr) && quoteErr.Code == "QUOTE_STALE" {
			err = storage.Err("QUOTE_STALE", quoteErr.Message, 409)
		}
		return OrderEstimate{}, storage.Order{}, storage.Fill{}, err
	}
	if !ec.estimate.CanSubmit {
		msg := "注文を確認できません"
		if len(ec.estimate.Reasons) > 0 {
			msg = strings.Join(ec.estimate.Reasons, " / ")
		}
		return s.estimateView(ec, in), storage.Order{}, storage.Fill{}, storage.Err("ORDER_NOT_SUBMITTABLE", msg, 409)
	}
	if (strings.TrimSpace(in.ExpectedPrice) != "" && !dec(in.ExpectedPrice).Equal(ec.quote.Price)) ||
		(strings.TrimSpace(in.ExpectedFXRate) != "" && !dec(in.ExpectedFXRate).Equal(ec.estimate.FXRate)) {
		return s.estimateView(ec, in), storage.Order{}, storage.Fill{}, priceChangedErr()
	}
	now := s.now()
	order := storage.Order{AccountID: ec.account.ID, InstrumentID: ec.in.ID, Symbol: ec.in.LocalSymbol, Name: ec.in.Name, Market: ec.in.Market,
		Currency: ec.in.Currency, Side: ec.req.Side, Product: rules.Cash, Effect: ec.req.Effect, Type: trading.Market,
		Quantity: ec.estimate.Quantity, AmountJPY: dec(in.AmountJPY), Status: trading.Active, TIF: trading.Day, Mode: rules.Easy,
		SettlementCurrency: ec.settle, Memo: trading.TrimMemo(in.Memo), RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version,
		CreatedAt: now, AcceptedAt: now}
	if ec.req.Side == trading.Sell && in.SellAll {
		order.AmountJPY = ec.estimate.GrossNative.Amount.Mul(ec.estimate.FXRate).Round(0)
	}
	var fill storage.Fill
	var replay *receipt
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			if rec, ok, err := s.Store.IdempotencyTx(ctx, tx, userID, meta.Key); err != nil {
				return err
			} else if ok {
				cached, err := decodeReceipt(rec)
				replay = &cached
				return err
			}
		}
		// Re-read account mode and exact balances after the price was frozen.
		acc, err := s.Store.AccountOwnedTx(ctx, tx, userID, ec.account.ID)
		if err != nil {
			return err
		}
		if in.ExpectedVersion > 0 && acc.Version != in.ExpectedVersion {
			return storage.Err("VERSION_CONFLICT", "口座が更新されました。再読み込みしてください。", 409)
		}
		if acc.Mode != rules.Easy {
			return storage.Err("MODE_BLOCKED", "かんたん注文はかんたん口座でのみ利用できます", 409)
		}
		quote, err := s.Store.QuoteTx(ctx, tx, ec.in.ID)
		if err != nil {
			return err
		}
		if !quote.Price.Equal(ec.quote.Price) {
			return priceChangedErr()
		}
		if !s.easyQuoteEligible(quote, ec.in.Market, s.now()) {
			return s.staleEasyQuoteErr(409, ec.in.Market)
		}
		// executeFillTx re-reads the mid rate inside this transaction. It must
		// be the mid the confirmed estimate was built from.
		if ec.in.Currency == money.USD {
			fxNow, err := s.Store.FXRateTx(ctx, tx)
			if err != nil {
				return err
			}
			if !fxNow.Equal(ec.fx) {
				return priceChangedErr()
			}
		}
		if err := s.Store.InsertOrderTx(ctx, tx, &order); err != nil {
			return err
		}
		f, err := s.executeFillTx(ctx, tx, &order, quote, "EASY_DISPLAYED_PRICE", quote.Price)
		if err != nil {
			return err
		}
		fill = f
		if meta != nil {
			body := mustJSON(receipt{Estimate: s.estimateView(ec, in), Order: order, Fill: fill})
			if err := s.Store.SaveIdempotencyTx(ctx, tx, userID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, body); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return s.estimateView(ec, in), storage.Order{}, storage.Fill{}, err
	}
	if replay != nil {
		return replay.Estimate, replay.Order, replay.Fill, nil
	}
	s.notifyExecution(ctx, fill)
	view := s.estimateView(ec, in)
	view.Quantity = fill.Quantity.String()
	view.Price = fill.Price.String()
	return view, order, fill, nil
}

func (s *Service) easyQuoteEligible(quote storage.Quote, market rules.Market, now time.Time) bool {
	open, _, _, _ := s.Rules.SessionAt(market, now)
	if open {
		return s.fullQuoteEligible(quote, market, now)
	}
	age := now.Sub(quote.MarketTime)
	return quote.PriceBasis == "TRADED" && !quote.MarketTime.IsZero() && age >= -storage.MaxQuoteClockSkew && age <= s.EasyMaxQuoteAge
}

func (s *Service) staleEasyQuoteErr(status int, market rules.Market) error {
	if open, _, _, _ := s.Rules.SessionAt(market, s.now()); open {
		// In session only a trade from this session counts; refreshing cannot help until one prints.
		return storage.Err("QUOTE_STALE", "直近の取引がないため、今は金額指定で注文できません。取引時間外は終値で注文できます。", status)
	}
	return storage.Err("QUOTE_STALE", "表示価格が古すぎます。価格を更新してください。", status)
}

func priceChangedErr() error {
	return storage.Err("PRICE_CHANGED", "価格が変わりました。新しい価格で確認してください", 409)
}
