package application

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// fractionHeld is the part of the holding below one share, which may be zero.
func fractionHeld(holdings []storage.Holding, instrumentID string) (decimal.Decimal, error) {
	for _, h := range holdings {
		if h.InstrumentID == instrumentID {
			return h.Quantity.Sub(h.Quantity.Truncate(0)), nil
		}
	}
	return decimal.Zero, storage.Err("NO_POSITION", "保有がありません", 404)
}

// remainderSale is the sale of a holding's fraction at the latest quote.
type remainderSale struct {
	account    storage.Account
	instrument storage.Instrument
	quantity   decimal.Decimal
	quote      storage.Quote
	estimate   trading.Estimate
}

func (s *Service) remainderSale(ctx context.Context, userID, accountID, instrumentID string) (remainderSale, error) {
	var r remainderSale
	var err error
	if r.account, err = s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return r, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	holdings, err := s.Store.Holdings(ctx, accountID)
	if err != nil {
		return r, err
	}
	if r.quantity, err = fractionHeld(holdings, instrumentID); err != nil {
		return r, err
	}
	if !r.quantity.IsPositive() {
		return r, storage.Err("NO_REMAINDER", "端株はありません", 409)
	}
	if r.quote, err = s.latestQuote(ctx, instrumentID); err != nil {
		return r, err
	}
	if r.instrument, err = s.Store.Instrument(ctx, instrumentID); err != nil {
		return r, err
	}
	in := r.instrument
	fx := decimal.NewFromInt(1)
	if in.Currency == money.USD {
		if fx, err = s.fxRate(ctx); err != nil {
			return r, err
		}
	}
	req := trading.Request{AccountID: accountID, InstrumentID: instrumentID, Symbol: in.LocalSymbol, Market: in.Market,
		Currency: in.Currency, Side: trading.Sell, Product: rules.Cash, Effect: rules.Close, Type: trading.Market,
		Quantity: r.quantity, AmountJPY: r.quantity.Mul(r.quote.Price).Mul(fx).Round(0), Mode: rules.Easy, SettlementCurrency: money.JPY}
	r.estimate, err = trading.EstimateOrder(trading.EstimateInput{Request: req, Price: r.quote.Price, FX: fx, FeePolicy: s.Rules.Fees,
		MarginTerms: s.Rules.ByMarket(in.Market).Margin, AvailableCash: money.Zero(money.JPY), AvailableQuantity: r.quantity, IsEasy: true, MarketOpen: true})
	if err != nil {
		return r, storage.Err("ORDER_NOT_SUBMITTABLE", "端株を売却できませんでした", 409)
	}
	return r, nil
}

// SellRemainder sells only the fractional part of a spot holding. It is
// available after any mode change and does not require easy mode.
//
// It executes the confirmed estimate: when quantity or expectedVersion are
// supplied they must still match, and price must be close to the latest quote,
// inside this transaction boundary. The sale fills at the latest quote.
func (s *Service) SellRemainder(ctx context.Context, userID, accountID, instrumentID, memo, quantity, price string, expectedVersion int, cmd *storage.IdemCommand) (storage.Order, storage.Fill, error) {
	// Fields in the order of the handler's response: a repeat gets the same bytes.
	type receipt struct {
		Fill  storage.Fill  `json:"fill"`
		Order storage.Order `json:"order"`
	}
	var saved receipt
	if done, err := s.Store.Replay(ctx, userID, cmd, &saved); err != nil || done {
		return saved.Order, saved.Fill, err
	}
	sale, err := s.remainderSale(ctx, userID, accountID, instrumentID)
	if err != nil {
		return storage.Order{}, storage.Fill{}, err
	}
	if expectedVersion > 0 && sale.account.Version != expectedVersion {
		return storage.Order{}, storage.Fill{}, storage.Err("VERSION_CONFLICT", "口座が更新されています。再確認してください", 409)
	}
	if quantity != "" {
		if q, err := money.ParseNumber(quantity); err != nil || !q.Equal(sale.quantity) {
			return storage.Order{}, storage.Fill{}, storage.Err("QUANTITY_CHANGED", "端株数量が変わりました。再確認してください", 409)
		}
	}
	// Without a confirmed price the one read here must hold.
	confirmed := sale.quote.Price
	if price != "" {
		if confirmed, err = money.ParseNumber(price); err != nil || !nearConfirmed(confirmed, sale.quote.Price) {
			return storage.Order{}, storage.Fill{}, priceChangedErr()
		}
	}
	if !sale.estimate.CanSubmit {
		return storage.Order{}, storage.Fill{}, storage.Err("ORDER_NOT_SUBMITTABLE", "端株を売却できませんでした", 409)
	}
	instr := sale.instrument
	now := s.now()
	o := storage.Order{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol, Name: instr.Name, Market: instr.Market,
		Currency: instr.Currency, Side: trading.Sell, Product: rules.Cash, Effect: rules.Close, Type: trading.Market, Quantity: sale.estimate.Quantity,
		Status: trading.Active, TIF: trading.Day, Mode: sale.account.Mode, SettlementCurrency: money.JPY, Memo: trading.TrimMemo(memo),
		RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version, CreatedAt: now, AcceptedAt: now}
	var f storage.Fill
	replayed := false
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if replayed, err = s.Store.ReplayTx(ctx, tx, userID, cmd, &saved); err != nil || replayed {
			return err
		}
		// The snapshot was validated before the transaction for a fast error,
		// but admission must be re-proven here: a concurrent buy/transfer/sell
		// can commit between the pre-check and this transaction.
		txAcc, err := s.Store.AccountOwnedTx(ctx, tx, userID, accountID)
		if err != nil {
			return storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
		}
		if expectedVersion > 0 && txAcc.Version != expectedVersion {
			return storage.Err("VERSION_CONFLICT", "口座が更新されています。再確認してください", 409)
		}
		txHoldings, err := s.Store.HoldingsTx(ctx, tx, accountID)
		if err != nil {
			return err
		}
		txRemainder, err := fractionHeld(txHoldings, instrumentID)
		if err != nil {
			return err
		}
		if !txRemainder.Equal(sale.quantity) {
			return storage.Err("QUANTITY_CHANGED", "端株数量が変わりました。再確認してください", 409)
		}
		txQuote, err := s.Store.QuoteTx(ctx, tx, instrumentID)
		if err != nil {
			return storage.Err("QUOTE_UNAVAILABLE", "価格を取得できません。再試行してください。", 503)
		}
		if txQuote.MarketTime.After(s.now().Add(storage.MaxQuoteClockSkew)) {
			return storage.Err("QUOTE_UNAVAILABLE", "価格時刻が不正です。価格を更新してください。", 503)
		}
		if !nearConfirmed(confirmed, txQuote.Price) {
			return priceChangedErr()
		}
		if err := s.Store.InsertOrderTx(ctx, tx, &o); err != nil {
			return err
		}
		q := txQuote
		q.ReceivedAt = now
		fill, err := s.executeFillTx(ctx, tx, &o, q, "SELL_REMAINDER", q.Price)
		if err != nil {
			return err
		}
		f = fill
		return s.Store.SaveReceiptTx(ctx, tx, userID, cmd, 200, receipt{Order: o, Fill: fill})
	})
	if err != nil {
		return storage.Order{}, storage.Fill{}, err
	}
	if replayed {
		return saved.Order, saved.Fill, nil
	}
	s.notifyExecution(ctx, f)
	return o, f, nil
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
	sale, err := s.remainderSale(ctx, userID, accountID, instrumentID)
	if err != nil {
		return SellRemainderEstimateView{}, err
	}
	est, instr := sale.estimate, sale.instrument
	nativeToJPY := decimal.NewFromInt(1)
	if instr.Currency == money.USD {
		nativeToJPY = est.FXRate
	}
	return SellRemainderEstimateView{AccountID: accountID, InstrumentID: instrumentID, Symbol: instr.LocalSymbol,
		Currency: string(instr.Currency), Quantity: est.Quantity.String(), Price: est.Price.String(),
		PriceTime: sale.quote.MarketTime.UTC().Format(time.RFC3339Nano), PriceSource: sale.quote.Source, AmountJPY: est.GrossNative.Amount.Mul(nativeToJPY).Round(0).String(),
		FeesNative: est.FeesNative.Amount.String(), FeesJPY: est.FeesNative.Amount.Mul(nativeToJPY).Round(0).String(), ProceedsJPY: est.TotalJPY.Amount.Round(0).String(),
		ExpectedVersion: sale.account.Version, CanSubmit: est.CanSubmit, Reasons: est.Reasons}, nil
}
