package httpapi_test

import (
	"context"
	"encoding/json"
	"github.com/shopspring/decimal"
	"io"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"net/http"
	"strings"
	"testing"
)

func TestOversizeTrailingDataCannotSell(t *testing.T) {
	f := newRemainderCommitFixture(t)
	raw, _ := json.Marshal(f.command)
	// Ordinary JSON followed by a body beyond the documented parser limit.
	// Invalid trailing bytes must never disappear before strict validation/hash.
	body := string(raw) + strings.Repeat(" ", (2<<20)-len(raw)) + `{"unexpected":"tail"}`
	req, _ := http.NewRequest("POST", f.ts.URL+f.path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "r10-oversize")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	req2, _ := http.NewRequest("POST", f.ts.URL+f.path, strings.NewReader(string(raw)+strings.Repeat(" ", (2<<20)-len(raw))+`DIFFERENT SUFFIX`))
	req2.Header = req.Header.Clone()
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	qty := f.holdingQuantity(t)
	if resp.StatusCode < 400 || qty != "10.01" {
		t.Fatalf("wanted reject with zero mutation; got HTTP %d holding=%s; different full body same key -> HTTP %d Idempotent-Replay=%s; response bytes=%d", resp.StatusCode, qty, resp2.StatusCode, resp2.Header.Get("Idempotent-Replay"), len(b))
	}
}

func newUSRemainderFixture(t *testing.T) (*remainderCommitFixture, application.AuthResult) {
	t.Helper()
	st, svc, ts, _, _ := durableSetup(t)
	t.Cleanup(ts.Close)
	ctx := context.Background()
	now := st.Now()
	_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	for id, p := range map[string]int64{"US:AAPL": 100, "FX:USDJPY": 150} {
		if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: id, Price: decimal.NewFromInt(p), Currency: money.USD, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	res, err := svc.Register(ctx, application.RegisterInput{Email: "review10-us@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = svc.PlaceEasy(ctx, res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "US:AAPL", Side: "BUY", AmountJPY: "10000", Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &remainderCommitFixture{store: st, svc: svc, ts: ts, token: res.Token, accountID: res.Account.ID, path: "/api/v1/accounts/" + res.Account.ID + "/holdings/US:AAPL/sell-remainder"}
	return f, res
}

func TestUSRemainderConfirmedProceedsMustMatchLedger(t *testing.T) {
	f, _ := newUSRemainderFixture(t)
	code, b := call(t, f.ts, f.token, "GET", f.path+"/estimate", nil, "")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	var est application.SellRemainderEstimateView
	if err := json.Unmarshal(b, &est); err != nil {
		t.Fatal(err)
	}
	before := decimal.RequireFromString(f.cashJPY(t))
	code, b = call(t, f.ts, f.token, "POST", f.path, map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}, "r10-us")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	after := decimal.RequireFromString(f.cashJPY(t))
	actual := after.Sub(before)
	if !actual.Equal(decimal.RequireFromString(est.ProceedsJPY)) {
		t.Fatalf("unchanged price/FX: confirmation proceeds=%s amount=%s fees=%s; actual cash credit=%s response=%s", est.ProceedsJPY, est.AmountJPY, est.FeesNative, actual, b)
	}
}

func TestManualFXReturnsActualExecutionRate(t *testing.T) {
	f, _ := newUSRemainderFixture(t)
	body := map[string]any{"fromCurrency": "JPY", "toCurrency": "USD", "amount": "10000"}
	code, b := call(t, f.ts, f.token, "POST", "/api/v1/conversions/quote", body, "")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	var reviewed application.ConversionQuote
	if err := json.Unmarshal(b, &reviewed); err != nil {
		t.Fatal(err)
	}
	now := f.store.Now()
	err := f.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: "FX:USDJPY", Price: decimal.NewFromInt(160), Currency: money.JPY, MarketTime: now, ProviderTime: now.AddDate(0, 0, 1), ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}")
	if err != nil {
		t.Fatal(err)
	}
	body["accountId"] = f.accountID
	code, b = call(t, f.ts, f.token, "POST", "/api/v1/conversions", body, "r10-fx")
	if code == 409 {
		return
	}
	if code != 201 {
		t.Fatal(code, string(b))
	}
	var executed application.ConversionQuote
	if err := json.Unmarshal(b, &executed); err != nil {
		t.Fatal(err)
	}
	// Manual FX previews are explicitly estimates. The receipt must report
	// the actual execution amount: 10000 / (160 + 0.25), rounded to four places.
	if reviewed.ToAmount != "66.5557" || executed.ToAmount != "62.4025" {
		t.Fatalf("preview=%s actual=%s", reviewed.ToAmount, executed.ToAmount)
	}
}

func TestRemainderPublicInputAndReplay(t *testing.T) {
	f := newRemainderCommitFixture(t)
	raw, _ := json.Marshal(f.command)
	for name, body := range map[string]string{"empty": "{}", "null": "null", "unknown": strings.TrimSuffix(string(raw), "}") + `,"unknown":true}`, "trailing": string(raw) + ` {}`, "malformed": `{"quantity":`} {
		req, _ := http.NewRequest("POST", f.ts.URL+f.path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+f.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "r10-bad-"+name)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 || f.holdingQuantity(t) != "10.01" {
			t.Fatalf("%s: status=%d quantity=%s", name, resp.StatusCode, f.holdingQuantity(t))
		}
	}
	code, b := call(t, f.ts, f.token, "POST", f.path, f.command, "r10-replay")
	if code != 200 {
		t.Fatal(code, string(b))
	}
	code, b2 := call(t, f.ts, f.token, "POST", f.path, f.command, "r10-replay")
	if code != 200 || strings.TrimSpace(string(b)) != strings.TrimSpace(string(b2)) {
		t.Fatal("non-identical replay", code, string(b), string(b2))
	}
	changed := map[string]any{"quantity": "0.02", "price": f.command["price"], "expectedVersion": f.command["expectedVersion"]}
	code, b = call(t, f.ts, f.token, "POST", f.path, changed, "r10-replay")
	if code != 409 || !strings.Contains(string(b), "IDEMPOTENCY_CONFLICT") {
		t.Fatal(code, string(b))
	}
	if f.sellOrders(t) != 1 || f.holdingQuantity(t) != "10" {
		t.Fatalf("unexpected mutation: sells=%d qty=%s", f.sellOrders(t), f.holdingQuantity(t))
	}
	var fills, ledgers int
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, f.accountID).Scan(&fills); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind='TRADE_SELL'`, f.accountID).Scan(&ledgers); err != nil {
		t.Fatal(err)
	}
	if fills != 2 || ledgers != 1 {
		t.Fatalf("fills=%d (buy+sell), sell-ledger=%d", fills, ledgers)
	}
}
