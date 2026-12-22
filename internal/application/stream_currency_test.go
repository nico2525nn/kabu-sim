package application

import (
	"context"
	"strings"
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

// Yahoo's stream has no currency. Only a venue that settles it may move the price.
func TestStreamWithoutCurrencyNeedsASupportedVenue(t *testing.T) {
	for venue, want := range map[string]string{"JPX": "850", "KSC": "1000", "NMS": "1000", "": "1000"} {
		e := newEnv(t, rules.Easy, "1000")
		ctx := context.Background()
		frame := stockStreamFrame("7203.T", "", 850, e.now.Add(time.Second))
		if venue != "" {
			frame.Data["exchange"] = venue
		}
		if err := e.svc.applyStreamFrame(ctx, frame); err != nil {
			t.Fatalf("venue %q: %v", venue, err)
		}
		if latest, err := e.store.Quote(ctx, e.inst.ID); err != nil || latest.Price.String() != want {
			t.Errorf("venue %q: latest = %s, %v; want %s", venue, latest.Price, err, want)
		}
	}
}

// Pre-market and lunch-break trades must not value accounts or fire alerts.
func TestStreamOutsideTheRegularSessionIsLeftOut(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	if _, err := e.svc.CreateAlert(ctx, e.user.ID, e.inst.ID, "BELOW", "900", nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC), "1000"},  // 12:00 JST
		{time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC), "1000"},  // 17:00 JST
		{time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC), "1000"}, // 08:00 JST
		{time.Date(2026, 12, 1, 0, 0, 1, 0, time.UTC), "850"},    // 09:00 JST
	} {
		e.setNow(tc.at)
		if err := e.svc.applyStreamFrame(ctx, stockStreamFrame("7203.T", "JPY", 850, tc.at)); err != nil {
			t.Fatal(err)
		}
		q, err := e.store.Quote(ctx, e.inst.ID)
		if err != nil || q.Price.String() != tc.want {
			t.Errorf("%s: price %s, %v; want %s", tc.at, q.Price, err, tc.want)
		}
		alerts, err := e.store.ActiveAlertsForInstrument(ctx, e.inst.ID)
		if err != nil || (len(alerts) == 1) != (tc.want == "1000") {
			t.Errorf("%s: %d active alerts, %v", tc.at, len(alerts), err)
		}
	}
}

// One order that cannot be evaluated must not hold back the others.
func TestAFailingOrderDoesNotStopTheRest(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	var ids []string
	for range 3 {
		_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
			Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, orders[0].ID)
	}
	if _, err := e.svc.CreateAlert(ctx, e.user.ID, e.inst.ID, "BELOW", "900", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB.Exec(`UPDATE orders SET rule_version='lost' WHERE id=?`, ids[1]); err != nil {
		t.Fatal(err)
	}
	// The price itself is fine, so its sender gets no error.
	if err := e.svc.applyStreamFrame(ctx, stockStreamFrame("7203.T", "JPY", 850, e.now.Add(time.Second))); err != nil {
		t.Errorf("the price was refused for somebody's order: %v", err)
	}
	q, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err == nil || !strings.Contains(err.Error(), ids[1]) {
		t.Errorf("the failing order was not reported: %v", err)
	}
	for i, want := range []string{"FILLED", "ACTIVE", "FILLED"} {
		if o, err := e.store.Order(ctx, ids[i]); err != nil || string(o.Status) != want {
			t.Errorf("order %d is %s, %v; want %s", i, o.Status, err, want)
		}
	}
	if alerts, err := e.store.ActiveAlertsForInstrument(ctx, e.inst.ID); err != nil || len(alerts) != 0 {
		t.Errorf("alert did not fire: %v %v", alerts, err)
	}
}

func TestMaintenancePrunesOldObservations(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	for _, age := range []time.Duration{72 * time.Hour, 24 * time.Hour} {
		at := e.now.Add(-age)
		if _, err := e.store.DB.Exec(`INSERT INTO observations(instrument_id,price,currency,market_time,provider_time,received_at,source,price_basis)
			VALUES(?,?,?,?,?,?,?,?)`, e.inst.ID, age.String(), "JPY", at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), "probe", "TRADED"); err != nil {
			t.Fatal(err)
		}
	}
	if rep := e.svc.RunMaintenance(ctx); len(rep.Errors) > 0 {
		t.Fatal(rep.Errors)
	}
	var kept string
	if err := e.store.DB.QueryRow(`SELECT group_concat(price) FROM observations WHERE source='probe'`).Scan(&kept); err != nil || kept != "24h0m0s" {
		t.Errorf("kept = %q, %v; want only the recent one", kept, err)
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
	noMarket, noCurrency := wrongMarket, wrongCurrency
	noMarket.Market, noCurrency.Currency = "", ""
	for _, candidate := range []marketprovider.ProviderQuote{wrongCurrency, wrongMarket, noMarket, noCurrency} {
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
