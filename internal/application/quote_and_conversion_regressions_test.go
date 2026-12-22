package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestPreMarketTickCannotFillAtRegularOpen(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	us, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:TEST", Market: rules.US, Exchange: "NMS", LocalSymbol: "TEST", ProviderSymbol: "TEST", Name: "Mock", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(time.Date(2026, 11, 30, 14, 31, 0, 0, time.UTC))
	mt := e.now.Add(-2 * time.Minute)
	q := storage.Quote{InstrumentID: us.ID, Price: decimal.NewFromInt(100), Currency: money.USD, MarketTime: mt, ProviderTime: mt, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED", MarketState: "PRE"}
	if err := e.store.UpsertQuote(ctx, q, "{}"); err != nil {
		t.Fatal(err)
	}
	_, orders, fills, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID, Side: "BUY", Product: "CASH", Type: "MARKET", Quantity: "1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fills) != 0 {
		t.Fatalf("premarket %s used after regular open %s; order %s", mt, e.now, orders[0].Status)
	}
}

func TestStaleObservationCannotImproveOCOStop(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1100", StopPrice: "900", Quantity: "100"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Minute))
	// Arrival history must remain available for diagnostics but cannot infer an execution.
	mt := e.now.Add(-2 * time.Minute)
	oldQ := storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(1200), Currency: money.JPY, MarketTime: mt, ProviderTime: mt, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED", Stale: true}
	if accepted, err := e.store.UpsertQuoteOrdered(ctx, oldQ, "{}"); err != nil || accepted {
		t.Fatalf("old observation accepted=%t, err=%v", accepted, err)
	}
	e.quote("800")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	for _, order := range orders {
		if order.ExitKind != "SL" {
			continue
		}
		live, fills, err := e.svc.Order(ctx, e.user.ID, order.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(fills) != 1 || !fills[0].Price.Equal(decimal.NewFromInt(800)) {
			t.Fatalf("stop status=%s fills=%+v", live.Status, fills)
		}
	}
}

func TestFutureStreamDoesNotMakeEasyTrade(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	future := e.now.Add(24 * time.Hour)
	f := marketprovider.StreamFrame{Type: "quote", Symbol: e.inst.ProviderSymbol, ReceivedAt: e.now.Format(time.RFC3339Nano), Data: map[string]any{"price": float64(9999), "time": future.UnixMilli(), "currency": "JPY"}}
	_ = e.svc.applyStreamFrame(ctx, f)
	_, _, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy"}, nil)
	if err != nil || !fill.Price.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("fill price=%s time=%s err=%v", fill.Price, fill.MarketTime, err)
	}
	q, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil || q.MarketTime.Equal(future) {
		t.Fatalf("future quote promoted: %v %v", q, err)
	}
}

func TestOldStaleResponseCannotDemoteLatestQuote(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	q, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	q.Stale = true
	q.MarketTime = q.MarketTime.Add(-time.Hour)
	if accepted, err := e.store.UpsertQuoteOrdered(ctx, q, "{}"); err != nil || accepted {
		t.Fatalf("older quote accepted=%t err=%v", accepted, err)
	}
	v, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil || v.Stale {
		t.Fatalf("latest mistakenly stale: %v %v", v.Stale, err)
	}
}

func TestRefreshDoesNotPretendMissingProviderResult(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"quotes":[],"errors":[{"symbol":"7203.T","code":"QUOTE_UNAVAILABLE","message":"upstream offline"}]}`))
	}))
	defer provider.Close()
	e.svc.Collector = marketprovider.New(provider.URL, "test")
	_, err := e.svc.RefreshQuote(ctx, e.inst.ID)
	if err == nil {
		t.Fatal("refresh returned success although requested symbol had no new valid response")
	}
}

func TestConvertCannotDebitWhenNothingIsReceived(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1", money.USD), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Convert(ctx, e.user.ID, e.acc.ID, money.USD, money.JPY, decimal.RequireFromString("0.0001"), nil); err == nil {
		t.Fatal("conversion must reject a zero payout")
	}
	balance, err := e.store.AvailableCash(ctx, e.acc.ID, money.USD)
	if err != nil || !balance.Equal(decimal.NewFromInt(1)) {
		t.Fatalf("USD balance=%s, err=%v", balance, err)
	}
}

func TestLegacyFutureQuoteCannotPriceRemainder(t *testing.T) {
	e := newEnv(t, rules.Easy, "3000")
	ctx := context.Background()
	e.easyBuy("1000")
	preview, err := e.svc.EstimateSellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a database written by a version without the source-time check.
	future := e.now.Add(24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := e.store.DB.ExecContext(ctx, "UPDATE quotes SET market_time=?,provider_time=? WHERE instrument_id=?", future, future, e.inst.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EstimateSellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID); err == nil {
		t.Fatal("estimated a remainder using a quote dated tomorrow")
	}
	if _, _, err := e.svc.SellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID, "", preview.Quantity, preview.Price, preview.ExpectedVersion, nil); err == nil {
		t.Fatal("settled a remainder using a quote dated tomorrow")
	}
	e.quote("3100")
	recovered, err := e.svc.EstimateSellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID)
	if err != nil || recovered.Price != "3100" {
		t.Fatalf("quote did not recover: price=%s err=%v", recovered.Price, err)
	}
}

func TestOCOEstimateAndPlacementValidateTheSameExitPrices(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	command := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "CASH", Effect: "CLOSE", Type: "OCO",
		LimitPrice: "950", StopPrice: "900", Quantity: "100"}
	for _, invalid := range []string{"950", "1100.5"} {
		command.LimitPrice = invalid
		if preview, err := e.svc.EstimateOrder(ctx, e.user.ID, command); err == nil && preview.CanSubmit {
			t.Fatalf("estimate accepted invalid OCO limit %s", invalid)
		}
		if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, command, nil); err == nil {
			t.Fatalf("placement accepted invalid OCO limit %s", invalid)
		}
	}
	command.LimitPrice = "1100"
	if preview, err := e.svc.EstimateOrder(ctx, e.user.ID, command); err != nil || !preview.CanSubmit {
		t.Fatalf("valid estimate rejected: reasons=%v err=%v", preview.Reasons, err)
	}
	if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, command, nil); err != nil || len(orders) != 2 {
		t.Fatalf("valid placement: orders=%d err=%v", len(orders), err)
	}
}
