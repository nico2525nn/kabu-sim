package httpapi_test

import (
	"context"
	"encoding/json"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
)

// Ordinary user flow, no direct holding mutations: buy JPY1785 of a USD100.13
// stock at USDJPY150, inspect remainder estimate, and sell it unchanged.
func TestRemainderPreviewNetMatchesCashAtUnchangedMarket(t *testing.T) {
	st, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	ctx := context.Background()
	now := st.Now()
	_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	for id, p := range map[string]string{"US:AAPL": "100.13", "FX:USDJPY": "150"} {
		if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: id, Price: decimal.RequireFromString(p), Currency: money.USD, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	res, err := svc.Register(ctx, application.RegisterInput{Email: "r11-client@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.PlaceEasy(ctx, res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "US:AAPL", Side: "BUY", AmountJPY: "1785", Type: "easy"}, nil); err != nil {
		t.Fatal(err)
	}
	f := remainderCommitFixture{store: st, svc: svc, ts: ts, token: res.Token, accountID: res.Account.ID, path: "/api/v1/accounts/" + res.Account.ID + "/holdings/US:AAPL/sell-remainder"}
	code, b := call(t, ts, res.Token, "GET", f.path+"/estimate", nil, "")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	var est application.SellRemainderEstimateView
	if err := json.Unmarshal(b, &est); err != nil {
		t.Fatal(err)
	}
	before := decimal.RequireFromString(f.cashJPY(t))
	code, b = call(t, ts, res.Token, "POST", f.path, map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}, "r11-unchanged-market")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	actual := decimal.RequireFromString(f.cashJPY(t)).Sub(before)
	t.Logf("quantity=%s price=%s preview grossJPY=%s feeNative=%s feesJPY=%s netJPY=%s actual cash=%s fill=%s", est.Quantity, est.Price, est.AmountJPY, est.FeesNative, est.FeesJPY, est.ProceedsJPY, actual, b)
	if !actual.Equal(decimal.RequireFromString(est.ProceedsJPY)) {
		t.Fatalf("unchanged market: preview netJPY=%s; actual cash credit=%s", est.ProceedsJPY, actual)
	}
}

// Whole confirmed amounts must use the final six-decimal quantity. This
// distinct stage mismatch is visible for a normal high-price common stock.
func TestEasyBuyEstimateUsesFinalQuantity(t *testing.T) {
	f, _ := newUSRemainderFixture(t)
	ctx := context.Background()
	now := f.store.Now()
	if err := f.store.UpsertQuote(ctx, storage.Quote{InstrumentID: "US:AAPL", Price: decimal.NewFromInt(700000), Currency: money.USD, MarketTime: now, ProviderTime: now.AddDate(0, 0, 1), ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
	command := map[string]any{"accountId": f.accountID, "instrumentId": "US:AAPL", "side": "BUY", "amountJpy": "10000", "type": "easy", "settlementCurrency": "JPY"}
	code, b := call(t, f.ts, f.token, "POST", "/api/v1/orders/estimate", command, "")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	var est application.OrderEstimate
	if err := json.Unmarshal(b, &est); err != nil {
		t.Fatal(err)
	}
	before := decimal.RequireFromString(f.cashJPY(t))
	code, b = call(t, f.ts, f.token, "POST", "/api/v1/orders/easy", command, "r11-final-quantity")
	if code != 201 {
		t.Fatal(code, string(b))
	}
	actual := before.Sub(decimal.RequireFromString(f.cashJPY(t)))
	t.Logf("estimate=%s actual cash debit=%s response=%s", est.TotalJPY, actual, b)
	if !actual.Equal(decimal.RequireFromString(est.TotalJPY)) {
		t.Fatalf("unchanged market: confirmed estimate=%s actual debit=%s", est.TotalJPY, actual)
	}
}
