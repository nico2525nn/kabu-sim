package application

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/domain/rules"
)

func stockStreamFrame(symbol, currency string, price float64, at time.Time) marketprovider.StreamFrame {
	data := map[string]any{"id": symbol, "price": price, "time": at.UnixMilli()}
	if currency != "" {
		data["currency"] = currency
	}
	return marketprovider.StreamFrame{Type: "quote", Symbol: symbol, ReceivedAt: at.Format(time.RFC3339Nano), Data: data}
}

func TestStockStreamCurrencyMismatchIsRejectedBeforeLatestOrFill(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("order: %v %+v", err, orders)
	}

	frame := stockStreamFrame("7203.T", "USD", 850, e.now.Add(time.Second))
	if err := e.svc.applyStreamFrame(ctx, frame); err == nil {
		t.Fatal("mismatched stream currency was accepted")
	}
	latest, qerr := e.store.Quote(ctx, e.inst.ID)
	if qerr != nil || !latest.Price.Equal(decimal.RequireFromString("1000")) {
		t.Fatalf("mismatched stream promoted latest: %s %v", latest.Price, qerr)
	}
	order, _ := e.store.Order(ctx, orders[0].ID)
	if order.Status != "ACTIVE" {
		t.Fatalf("mismatched stream evaluated order: %s", order.Status)
	}
}

func TestStockStreamMissingCurrencyIsRejected(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	frame := stockStreamFrame("7203.T", "", 850, e.now.Add(time.Second))
	if err := e.svc.applyStreamFrame(context.Background(), frame); err == nil {
		t.Fatal("missing stock stream currency was accepted")
	}
}

func TestStockPollMarketAndCurrencyMustMatchBeforeLatestOrFill(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("order: %v %+v", err, orders)
	}
	wrongCurrency := marketprovider.ProviderQuote{Symbol: e.inst.ProviderSymbol, Market: "JP", Currency: "USD",
		Price: "850", MarketTime: e.now.Add(time.Second).Format(time.RFC3339), MarketState: "OPEN", Source: "collector"}
	wrongMarket := wrongCurrency
	wrongMarket.Market, wrongMarket.Currency = "US", "JPY"
	for _, candidate := range []marketprovider.ProviderQuote{wrongCurrency, wrongMarket} {
		if err := e.svc.ingestQuoteResponse(ctx, marketprovider.QuoteResponse{Quotes: []marketprovider.ProviderQuote{candidate}}, true); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil || latest.Price.String() != "1000" {
		t.Fatalf("latest: %s %v", latest.Price, err)
	}
	order, _ := e.store.Order(ctx, orders[0].ID)
	if order.Status != "ACTIVE" {
		t.Fatalf("mismatched poll evaluated order: %s", order.Status)
	}
}
