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

// orderNumbers are the numeric fields of an order, read once at the door. An
// unreadable stop-loss must refuse the order, not place it without protection.
type orderNumbers struct {
	quantity, amountJPY                         decimal.Decimal
	limitPrice, stopPrice, takeProfit, stopLoss decimal.Decimal
	expectedPrice, expectedFXRate               decimal.Decimal
}

func (in OrderInput) numbers() (orderNumbers, error) {
	var n orderNumbers
	for _, f := range []struct {
		label, text string
		to          *decimal.Decimal
	}{
		{"数量", in.Quantity, &n.quantity}, {"金額", in.AmountJPY, &n.amountJPY},
		{"指値", in.LimitPrice, &n.limitPrice}, {"逆指値", in.StopPrice, &n.stopPrice},
		{"利確価格", in.TakeProfitPrice, &n.takeProfit}, {"損切り価格", in.StopLossPrice, &n.stopLoss},
		{"確認した価格", in.ExpectedPrice, &n.expectedPrice}, {"確認した為替レート", in.ExpectedFXRate, &n.expectedFXRate},
	} {
		d, err := money.ParseNumber(f.text)
		if err != nil || d.IsNegative() {
			return orderNumbers{}, storage.Err("VALIDATION", f.label+"は0以上の半角数字で入力してください", 400)
		}
		*f.to = d
	}
	return n, nil
}

func (n orderNumbers) hasExit() bool { return n.takeProfit.IsPositive() || n.stopLoss.IsPositive() }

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

func parseEffect(s string) (rules.Effect, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return rules.Open, nil
	}
	if s == "OPEN" || s == "CLOSE" {
		return rules.Effect(s), nil
	}
	return "", storage.Err("VALIDATION", "effect must be OPEN or CLOSE", 400)
}

func (s *Service) EstimateOrder(ctx context.Context, userID string, in OrderInput) (OrderEstimate, error) {
	ec, err := s.buildEstimate(ctx, userID, in, strings.EqualFold(in.Type, "easy"))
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
		OCO: strings.EqualFold(in.Type, "OCO"), Bracket: ec.n.hasExit()}
	if !ec.marketOpen && ec.req.Mode == rules.Full {
		view.Reasons = append(view.Reasons, "市場時間外のため、次の通常取引に予約されます。")
	}
	return view
}

// errPriceMoved means a price or rate changed between reading it and committing.
var errPriceMoved = errors.New("price moved before the commit")

// PlaceEasy executes an immediate amount-based cash order. It is deliberately
// separate from full orders: no limit/stop semantics, no margin opening.
//
// A live price can change while the order is being placed. The order is then
// rebuilt at the new price, which must still be close to the confirmed one.
func (s *Service) PlaceEasy(ctx context.Context, userID string, in OrderInput, cmd *storage.IdemCommand) (OrderEstimate, storage.Order, storage.Fill, error) {
	for attempt := 0; ; attempt++ {
		view, order, fill, err := s.placeEasy(ctx, userID, in, cmd)
		if !errors.Is(err, errPriceMoved) {
			return view, order, fill, err
		}
		if attempt == 4 {
			return view, order, fill, priceChangedErr()
		}
	}
}

func (s *Service) placeEasy(ctx context.Context, userID string, in OrderInput, cmd *storage.IdemCommand) (OrderEstimate, storage.Order, storage.Fill, error) {
	type receipt struct {
		Estimate OrderEstimate `json:"estimate"`
		Fill     storage.Fill  `json:"fill"`
		Order    storage.Order `json:"order"`
	}
	var saved receipt
	if done, err := s.Store.Replay(ctx, userID, cmd, &saved); err != nil || done {
		return saved.Estimate, saved.Order, saved.Fill, err
	}
	in.Type = "easy"
	ec, err := s.buildEstimate(ctx, userID, in, true)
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
	if (strings.TrimSpace(in.ExpectedPrice) != "" && !nearConfirmed(ec.n.expectedPrice, ec.quote.Price)) ||
		(strings.TrimSpace(in.ExpectedFXRate) != "" && !nearConfirmed(ec.n.expectedFXRate, ec.estimate.FXRate)) {
		return s.estimateView(ec, in), storage.Order{}, storage.Fill{}, priceChangedErr()
	}
	now := s.now()
	order := storage.Order{AccountID: ec.account.ID, InstrumentID: ec.in.ID, Symbol: ec.in.LocalSymbol, Name: ec.in.Name, Market: ec.in.Market,
		Currency: ec.in.Currency, Side: ec.req.Side, Product: rules.Cash, Effect: ec.req.Effect, Type: trading.Market,
		Quantity: ec.estimate.Quantity, AmountJPY: ec.n.amountJPY, Status: trading.Active, TIF: trading.Day, Mode: rules.Easy,
		SettlementCurrency: ec.settle, Memo: trading.TrimMemo(in.Memo), RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version,
		CreatedAt: now, AcceptedAt: now}
	if ec.req.Side == trading.Sell && in.SellAll {
		order.AmountJPY = ec.estimate.GrossNative.Amount.Mul(ec.estimate.FXRate).Round(0)
	}
	var fill storage.Fill
	replayed := false
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if replayed, err = s.Store.ReplayTx(ctx, tx, userID, cmd, &saved); err != nil || replayed {
			return err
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
			return errPriceMoved
		}
		if !s.easyQuoteEligible(quote, ec.in.Market, s.now()) {
			return s.staleEasyQuoteErr(409, ec.in.Market)
		}
		// executeFillTx re-reads the mid rate inside this transaction. It must
		// be the mid this estimate was built from.
		if ec.in.Currency == money.USD {
			fxNow, err := s.Store.FXRateTx(ctx, tx)
			if err != nil {
				return err
			}
			if !fxNow.Equal(ec.fx) {
				return errPriceMoved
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
		return s.Store.SaveReceiptTx(ctx, tx, userID, cmd, 201, receipt{Estimate: s.estimateView(ec, in), Order: order, Fill: fill})
	})
	if err != nil {
		return s.estimateView(ec, in), storage.Order{}, storage.Fill{}, err
	}
	if replayed {
		return saved.Estimate, saved.Order, saved.Fill, nil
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
		return storage.Err("QUOTE_STALE", "直近の取引がないため、今は金額指定で注文できません。取引時間外は最後に取得した価格で注文できます。", status)
	}
	return storage.Err("QUOTE_STALE", "表示価格が古すぎます。価格を更新してください。", status)
}

// confirmedPriceTolerance is how far a price or rate may move from the one the
// user confirmed. Live prices change every second, so an exact match would refuse
// most orders. The fill always uses the current price, never the confirmed one.
var confirmedPriceTolerance = decimal.RequireFromString("0.005")

func nearConfirmed(confirmed, current decimal.Decimal) bool {
	return current.Sub(confirmed).Abs().LessThanOrEqual(confirmed.Mul(confirmedPriceTolerance))
}

func priceChangedErr() error {
	return storage.Err("PRICE_CHANGED", "価格が変わりました。新しい価格で確認してください", 409)
}
