package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func cashBalanceJPY(t *testing.T, e *testEnv) decimal.Decimal {
	t.Helper()
	xs, err := e.store.CashBalances(context.Background(), e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range xs {
		if x.Currency == money.JPY {
			return x.Amount
		}
	}
	t.Fatal("JPY cash missing")
	return decimal.Zero
}

func TestDividendWaitsForPaymentDate(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	ctx := context.Background()
	before := cashBalanceJPY(t, e)
	day := e.now.Format("2006-01-02")
	_, err := e.store.UpsertCorporateAction(ctx, action("review3-future-pay", "DIVIDEND", day, "2026-12-10", "1", "10"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ApplyCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	after := cashBalanceJPY(t, e)
	if !after.Equal(before) {
		t.Fatalf("paid before verified payment date: before=%s after=%s now=%s pay=2026-12-10", before, after, e.now)
	}
}

func TestSoldAfterExDateStillReceivesDividend(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	ctx := context.Background()
	e.now = time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	e.quote("1000")
	_, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", SellAll: true, Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := cashBalanceJPY(t, e)
	_, err = e.store.UpsertCorporateAction(ctx, action("review3-sold-div", "DIVIDEND", "2026-12-01", "2026-12-10", "1", "10"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.svc.ApplyCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	after := cashBalanceJPY(t, e)
	if !after.Sub(before).Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("ex-date holding100 sold later: payment delta=%s want1000", after.Sub(before))
	}
}

func TestPostExAdditionDoesNotGetDividend(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	ctx := context.Background()
	e.now = time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	e.quote("1000")
	e.easyBuy("100000")
	e.now = time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	e.quote("1000")
	before := cashBalanceJPY(t, e)
	_, err := e.store.UpsertCorporateAction(ctx, action("review3-added-div", "DIVIDEND", "2026-12-01", "2026-12-10", "1", "10"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.svc.ApplyCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	after := cashBalanceJPY(t, e)
	if !after.Sub(before).Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("100 eligible +100 post-ex shares: dividend delta=%s want1000", after.Sub(before))
	}
}

func TestHistoricalSplitDoesNotAdjustNewPurchase(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	ctx := context.Background()
	_, err := e.store.UpsertCorporateAction(ctx, action("review3-oldsplit", "SPLIT", "2020-01-01", "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.svc.ApplyCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	hs, err := e.store.Holdings(ctx, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 1 || !hs[0].Quantity.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("post-split purchase adjusted by historical event: %+v", hs)
	}
}

func TestAppliedSplitCorrectionCannotRewriteProvenanceOnly(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(e.now.AddDate(0, 0, 1))
	ctx := context.Background()
	day := e.now.Format("2006-01-02")
	a, err := e.store.UpsertCorporateAction(ctx, action("review3-correction", "SPLIT", day, "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("initial split not applied: %+v", hs)
	}
	updated, err := e.store.UpsertCorporateAction(ctx, action("review3-correction", "SPLIT", day, "", "4", "0"))
	if err == nil {
		if !updated.Ratio.Equal(decimal.NewFromInt(2)) {
			t.Fatalf("applied event silently rewritten to ratio=%s", updated.Ratio)
		}
		if _, err = e.store.ApplyCorporateAction(ctx, updated.ID); err != nil {
			t.Fatal(err)
		}
	}
	hs, _ = e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("applied event correction changed holding: %+v", hs)
	}
}

func TestStreamReconnectsSameSubscription(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	var calls atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	ss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte("{\"type\":\"subscribed\",\"symbols\":[\"USDJPY=X\"]}\n"))
	}))
	defer ss.Close()
	e.svc.Collector = marketprovider.New(ss.URL, "")
	done := make(chan struct{})
	go func() { defer close(done); e.svc.RunQuoteStream(ctx) }()
	<-ctx.Done()
	if calls.Load() < 2 {
		t.Fatalf("stream closed, same subscription never reconnected: requests=%d want>=2", calls.Load())
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream worker did not stop")
	}
}

func TestHalfDayNextCloseUsesNextDaySchedule(t *testing.T) {
	r := rules.Current()
	ny, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 11, 27, 14, 0, 0, 0, ny)
	got, err := r.NextSessionClose(rules.US, now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 30, 16, 0, 0, 0, ny)
	if !got.Equal(want) {
		t.Errorf("after half-day close next DAY expiry=%s want=%s", got.In(ny), want)
	}
	open, err := r.NextOpen(rules.US, now)
	if err != nil {
		t.Fatal(err)
	}
	if open.In(ny).Minute() != 30 {
		t.Fatalf("next US open=%s, want09:30", open.In(ny))
	}
}

func TestUSActionNotAppliedBeforeLocalEffectiveDate(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	in, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NASDAQ", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	// 01:00 UTC Nov30 is Sunday Nov29 20:00 New York. Still pre-effective date.
	_, err = e.store.DB.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,quantity,avg_cost,cost_basis_native,currency,opened_at,updated_at) VALUES('review3-us-holding',?,?,'AAPL','Apple','US','100','100','10000','USD','2026-11-20T15:00:00Z','2026-11-20T15:00:00Z')`, e.acc.ID, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.store.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: "review3-us-beforedate", InstrumentID: in.ID, ActionType: "SPLIT", ExDate: "2026-11-30", Ratio: decimal.NewFromInt(2), Currency: money.USD, Status: "VERIFIED", Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.svc.ApplyCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	hs, err := e.store.Holdings(ctx, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hs {
		if h.InstrumentID == in.ID && !h.Quantity.Equal(decimal.NewFromInt(100)) {
			t.Fatalf("US split applied Sunday before local exdate: qty=%s UTC=%s", h.Quantity, e.now)
		}
	}
}

// A share bought within the first second of the ex-date has no right to the dividend.
func TestDividendCutoffCountsFractionsOfASecond(t *testing.T) {
	for _, tc := range []struct {
		offset time.Duration
		paid   bool
	}{{-500 * time.Millisecond, true}, {0, false}, {500 * time.Millisecond, false}} {
		e := newEnv(t, rules.Easy, "1000")
		midnight := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC) // Dec 1, 00:00 JST
		e.setNow(midnight.Add(tc.offset))
		e.easyBuy("100000")
		e.setNow(midnight.Add(12 * time.Hour))
		before := totalDividendCash(t, e)
		ingestCorporateJSON(t, e, "7203.T", dividendItem("", "10", "JPY"))
		if got := totalDividendCash(t, e).Sub(before); got.IsPositive() != tc.paid {
			t.Errorf("bought %s from midnight: paid %s", tc.offset, got)
		}
	}
}
