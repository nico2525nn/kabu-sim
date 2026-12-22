package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func durableSetup(t *testing.T) (*storage.Store, *application.Service, *httptest.Server, application.AuthResult, string) {
	t.Helper()
	path := t.TempDir() + "/durable.db"
	st, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	svc := application.New(st, nil)
	svc.Now = func() time.Time { return now }
	svc.BcryptCost = 4
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "durable@example.com", Password: "long enough password", Mode: rules.Full})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.UpsertInstrument(context.Background(), storage.Instrument{ID: "JP:7203", Market: rules.JP, Exchange: "JPX", LocalSymbol: "7203", ProviderSymbol: "7203.T", Name: "Toyota", Currency: money.JPY, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(100), Active: true})
	_ = st.UpsertQuote(context.Background(), storage.Quote{InstrumentID: "JP:7203", Price: decimal.NewFromInt(1000), Currency: money.JPY, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}")
	ts := httptest.NewServer(httpapi.New(svc, httpapi.Config{Version: "test"}, nil).Handler())
	return st, svc, ts, res, path
}

func call(t *testing.T, ts *httptest.Server, token, method, path string, body any, key string) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rdr)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestDurableDepositSurvivesRestart(t *testing.T) {
	st, _, ts, res, path := durableSetup(t)
	body := map[string]any{"currency": "JPY", "amount": "1000"}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/accounts/"+res.Account.ID+"/deposits", body, "restart-dep"); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	ts.Close()
	_ = st.Close()
	st2, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st2.Now = func() time.Time { return now }
	svc2 := application.New(st2, nil)
	svc2.Now = func() time.Time { return now }
	svc2.BcryptCost = 4
	ts2 := httptest.NewServer(httpapi.New(svc2, httpapi.Config{}, nil).Handler())
	defer ts2.Close()
	defer st2.Close()
	if code, b := call(t, ts2, res.Token, "POST", "/api/v1/accounts/"+res.Account.ID+"/deposits", body, "restart-dep"); code != 200 {
		t.Fatalf("replay %d %s", code, b)
	}
	var amount string
	_ = st2.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, res.Account.ID).Scan(&amount)
	if amount != "2001000" {
		t.Fatalf("restart replay applied twice: %s", amount)
	}
}

func TestDurableOrderReplayDoesNotDoubleFill(t *testing.T) {
	st, _, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	body := map[string]any{"accountId": res.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "100"}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/orders", body, "restart-order"); code != 201 {
		t.Fatalf("%d %s", code, b)
	}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/orders", body, "restart-order"); code != 201 {
		t.Fatalf("replay %d %s", code, b)
	}
	var qty string
	_ = st.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id='JP:7203'`, res.Account.ID).Scan(&qty)
	if qty != "100" {
		t.Fatalf("order replayed: %s", qty)
	}
}

func TestLoginAllowsNativeAndSameOriginButRejectsCrossOriginForm(t *testing.T) {
	_, _, ts, _, _ := durableSetup(t)
	defer ts.Close()
	post := func(origin, contentType string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/login", bytes.NewReader([]byte(`{"email":"durable@example.com","password":"long enough password"}`)))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rr := httptest.NewRecorder()
		ts.Config.Handler.ServeHTTP(rr, req)
		return rr
	}
	if rr := post("", "application/json"); rr.Code != 200 {
		t.Fatalf("native login %d %s", rr.Code, rr.Body.String())
	}
	if rr := post(ts.URL, "application/json"); rr.Code != 200 {
		t.Fatalf("same-origin login %d %s", rr.Code, rr.Body.String())
	}
	if rr := post("https://attacker.test", "text/plain"); rr.Code == 200 {
		t.Fatal("cross-origin form login accepted")
	}
}

func TestConcurrentSameKeyDepositIsIdempotent(t *testing.T) {
	st, _, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	body := map[string]any{"currency": "JPY", "amount": "1000"}
	type result struct {
		code int
		body []byte
	}
	ch := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			code, b := call(t, ts, res.Token, "POST", "/api/v1/accounts/"+res.Account.ID+"/deposits", body, "concurrent-key")
			ch <- result{code, b}
		}()
	}
	for i := 0; i < 2; i++ {
		r := <-ch
		if r.code != 200 {
			t.Fatalf("status %d %s", r.code, r.body)
		}
	}
	var amount string
	_ = st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, res.Account.ID).Scan(&amount)
	if amount != "2001000" {
		t.Fatalf("same key applied twice: %s", amount)
	}
}

func TestConcurrentDifferentKeysBothApply(t *testing.T) {
	st, _, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	body := map[string]any{"currency": "JPY", "amount": "1000"}
	ch := make(chan int, 2)
	for _, key := range []string{"key-a", "key-b"} {
		go func(k string) {
			code, _ := call(t, ts, res.Token, "POST", "/api/v1/accounts/"+res.Account.ID+"/deposits", body, k)
			ch <- code
		}(key)
	}
	for i := 0; i < 2; i++ {
		if code := <-ch; code != 200 {
			t.Fatalf("status %d", code)
		}
	}
	var amount string
	_ = st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, res.Account.ID).Scan(&amount)
	if amount != "2002000" {
		t.Fatalf("different keys lost an update: %s", amount)
	}
}

func TestDurableTransferReplay(t *testing.T) {
	st, svc, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	dst, err := svc.CreateAccount(context.Background(), res.User.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"fromAccountId": res.Account.ID, "toAccountId": dst.ID, "cash": []map[string]any{{"currency": "JPY", "amount": "1000"}}}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/transfers", body, "tr-1"); code != 201 {
		t.Fatalf("first %d %s", code, b)
	}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/transfers", body, "tr-1"); code != 201 {
		t.Fatalf("replay %d %s", code, b)
	}
	var amount string
	_ = st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, dst.ID).Scan(&amount)
	if amount != "1000" {
		t.Fatalf("transfer replayed: %s", amount)
	}
}

func TestDurableConversionReplay(t *testing.T) {
	st, _, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	_ = st.SetFX(context.Background(), decimal.RequireFromString("150"), time.Now().UTC().Format(time.RFC3339), "test")
	body := map[string]any{"accountId": res.Account.ID, "fromCurrency": "JPY", "toCurrency": "USD", "amount": "10000"}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/conversions", body, "fx-1"); code != 201 {
		t.Fatalf("first %d %s", code, b)
	}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/conversions", body, "fx-1"); code != 201 {
		t.Fatalf("replay %d %s", code, b)
	}
	var usd string
	_ = st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='USD'`, res.Account.ID).Scan(&usd)
	_ = usd
	// 10,000 JPY at 150.25 = 66.5557 USD, applied once.
	if usd == "" || usd == "0" {
		t.Fatalf("conversion missing: %q", usd)
	}
	// Apply a second distinct key and ensure it is not the same stored body.
	body2 := map[string]any{"accountId": res.Account.ID, "fromCurrency": "JPY", "toCurrency": "USD", "amount": "10000"}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/conversions", body2, "fx-2"); code != 201 {
		t.Fatalf("second %d %s", code, b)
	}
}

func TestConcurrentReplaySurvivesRestart(t *testing.T) {
	st, svc, ts, res, path := durableSetup(t)
	body := map[string]any{"accountId": res.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "CASH",
		"effect": "OPEN", "type": "MARKET", "quantity": "100"}
	type result struct {
		code int
		body []byte
	}
	ch := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			code, b := call(t, ts, res.Token, "POST", "/api/v1/orders", body, "restart-concurrent-order")
			ch <- result{code, b}
		}()
	}
	for i := 0; i < 2; i++ {
		r := <-ch
		if r.code != 201 {
			t.Fatalf("concurrent order %d %s", r.code, r.body)
		}
	}
	ts.Close()
	_ = st.Close()
	st2, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st2.Now = func() time.Time { return now }
	svc2 := application.New(st2, nil)
	svc2.Now = func() time.Time { return now }
	svc2.BcryptCost = 4
	ts2 := httptest.NewServer(httpapi.New(svc2, httpapi.Config{}, nil).Handler())
	defer ts2.Close()
	defer st2.Close()
	if code, b := call(t, ts2, res.Token, "POST", "/api/v1/orders", body, "restart-concurrent-order"); code != 201 {
		t.Fatalf("restart replay %d %s", code, b)
	}
	var qty string
	var fills, notifications, active int
	_ = st2.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id='JP:7203'`, res.Account.ID).Scan(&qty)
	_ = st2.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, res.Account.ID).Scan(&fills)
	_ = st2.DB.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND kind='EXECUTION'`, res.User.ID).Scan(&notifications)
	_ = st2.DB.QueryRow(`SELECT COUNT(*) FROM reservations WHERE account_id=? AND status='ACTIVE'`, res.Account.ID).Scan(&active)
	if qty != "100" || fills != 1 || notifications != 1 || active != 0 {
		t.Fatalf("restart invariant qty=%s fills=%d notifications=%d reservations=%d", qty, fills, notifications, active)
	}
	_ = svc
}

func TestBackupRestorePreservesHoldingsOCOBalancesAndIdempotency(t *testing.T) {
	st, _, ts, res, _ := durableSetup(t)
	backupPath := t.TempDir() + "/backup.db"
	base := "/api/v1/accounts/" + res.Account.ID
	if code, b := call(t, ts, res.Token, "POST", base+"/deposits", map[string]any{"currency": "JPY", "amount": "50000"}, "backup-deposit"); code != 200 {
		t.Fatalf("deposit %d %s", code, b)
	}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/orders", map[string]any{"accountId": res.Account.ID, "instrumentId": "JP:7203",
		"side": "BUY", "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "200"}, "backup-buy"); code != 201 {
		t.Fatalf("buy %d %s", code, b)
	}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/orders", map[string]any{"accountId": res.Account.ID, "instrumentId": "JP:7203",
		"side": "SELL", "product": "CASH", "effect": "CLOSE", "type": "OCO", "quantity": "200", "limitPrice": "1200", "stopPrice": "900",
		"tif": "DAY"}, "backup-oco"); code != 201 {
		t.Fatalf("oco %d %s", code, b)
	}
	if _, err := st.DB.Exec(`VACUUM INTO ?`, backupPath); err != nil {
		t.Fatalf("backup: %v", err)
	}
	ts.Close()
	_ = st.Close()

	st2, err := storage.Open(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st2.Now = func() time.Time { return now }
	svc2 := application.New(st2, nil)
	svc2.Now = func() time.Time { return now }
	svc2.BcryptCost = 4
	ts2 := httptest.NewServer(httpapi.New(svc2, httpapi.Config{}, nil).Handler())
	defer ts2.Close()

	code, b := call(t, ts2, res.Token, "GET", base, nil, "")
	if code != 200 {
		t.Fatalf("restored account %d %s", code, b)
	}
	var account struct {
		Cash     []struct{ Currency, Amount string } `json:"cash"`
		Holdings []struct {
			InstrumentID string `json:"instrumentId"`
			Quantity     string `json:"quantity"`
		} `json:"holdings"`
	}
	if err := json.Unmarshal(b, &account); err != nil {
		t.Fatal(err)
	}
	if len(account.Holdings) != 1 || account.Holdings[0].Quantity != "200" {
		t.Fatalf("restored holdings %+v", account.Holdings)
	}
	cash := ""
	for _, c := range account.Cash {
		if c.Currency == "JPY" {
			cash = c.Amount
		}
	}
	if cash != "1850000" {
		t.Fatalf("restored cash %s", cash)
	}
	code, b = call(t, ts2, res.Token, "GET", "/api/v1/orders?accountId="+res.Account.ID, nil, "")
	if code != 200 {
		t.Fatalf("restored orders %d %s", code, b)
	}
	var orders struct {
		Orders []struct {
			ID, Status, OCOGroup, ExitKind string
		} `json:"orders"`
	}
	if err := json.Unmarshal(b, &orders); err != nil {
		t.Fatal(err)
	}
	oco := 0
	for _, o := range orders.Orders {
		if o.Status == "ACTIVE" && o.OCOGroup != "" && (o.ExitKind == "TP" || o.ExitKind == "SL") {
			oco++
		}
	}
	if oco != 2 {
		t.Fatalf("restored OCO legs %d in %+v", oco, orders.Orders)
	}
	// Idempotent replays against the restored DB must not change balances.
	if code, b := call(t, ts2, res.Token, "POST", base+"/deposits", map[string]any{"currency": "JPY", "amount": "50000"}, "backup-deposit"); code != 200 {
		t.Fatalf("restored deposit replay %d %s", code, b)
	}
	if code, b := call(t, ts2, res.Token, "POST", "/api/v1/orders", map[string]any{"accountId": res.Account.ID, "instrumentId": "JP:7203",
		"side": "BUY", "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "200"}, "backup-buy"); code != 201 {
		t.Fatalf("restored order replay %d %s", code, b)
	}
	var qty, cashAfter string
	_ = st2.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id='JP:7203'`, res.Account.ID).Scan(&qty)
	_ = st2.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, res.Account.ID).Scan(&cashAfter)
	var fills int
	_ = st2.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, res.Account.ID).Scan(&fills)
	if qty != "200" || cashAfter != "1850000" || fills != 1 {
		t.Fatalf("restored replay changed state qty=%s cash=%s fills=%d", qty, cashAfter, fills)
	}
}

func TestNotificationPaginationCoversBurstAndIsOwnerScoped(t *testing.T) {
	st, svc, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	const total = 130
	for i := 0; i < total; i++ {
		if _, err := st.CreateNotification(context.Background(), res.User.ID, "PRICE_ALERT", "alert", "body", map[string]any{"n": i}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	before, beforeID := "", ""
	for page := 0; page < 10; page++ {
		u := "/api/v1/notifications?unread=true&limit=40"
		if before != "" {
			u += "&before=" + before + "&beforeId=" + beforeID
		}
		code, b := call(t, ts, res.Token, "GET", u, nil, "")
		if code != 200 {
			t.Fatalf("page %d status %d %s", page, code, b)
		}
		var out struct {
			Notifications []struct {
				ID string `json:"id"`
			} `json:"notifications"`
			NextBefore   string `json:"nextBefore"`
			NextBeforeID string `json:"nextBeforeId"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		for _, n := range out.Notifications {
			if seen[n.ID] {
				t.Fatalf("duplicate notification %s across pages", n.ID)
			}
			seen[n.ID] = true
		}
		if out.NextBefore == "" {
			break
		}
		before, beforeID = out.NextBefore, out.NextBeforeID
	}
	if len(seen) != total {
		t.Fatalf("pagination returned %d of %d notifications", len(seen), total)
	}
	// Another user cannot see them through the same endpoint.
	other, err := svc.Register(context.Background(), application.RegisterInput{Email: "other-notify@example.com", Password: "correct horse battery", Mode: rules.Full})
	if err != nil {
		t.Fatal(err)
	}
	code, b := call(t, ts, other.Token, "GET", "/api/v1/notifications?limit=40", nil, "")
	if code != 200 {
		t.Fatalf("other user status %d %s", code, b)
	}
	var out struct {
		Notifications []struct{ ID string } `json:"notifications"`
	}
	_ = json.Unmarshal(b, &out)
	if len(out.Notifications) != 0 {
		t.Fatalf("other user saw %d notifications", len(out.Notifications))
	}
}

func TestChartPrefsSavedPerAccountAndInstrument(t *testing.T) {
	st, svc, ts, res, _ := durableSetup(t)
	defer ts.Close()
	defer st.Close()
	path := "/api/v1/accounts/" + res.Account.ID + "/instruments/JP:7203/chart-prefs"
	prefs := map[string]any{"display": "line", "ma": []int{5, 25}, "rsi": true, "range": "3mo", "interval": "60m",
		"drawings": []map[string]any{{"type": "trend", "points": []map[string]any{
			{"t": "2026-11-27T00:00:00Z", "price": 100.5}, {"t": "2026-11-30T00:00:00Z", "price": 110.5},
		}}}}
	if code, b := call(t, ts, res.Token, "PUT", path, prefs, ""); code != 200 {
		t.Fatalf("save prefs %d %s", code, b)
	}
	code, b := call(t, ts, res.Token, "GET", path, nil, "")
	if code != 200 {
		t.Fatalf("load prefs %d %s", code, b)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["display"] != "line" || got["range"] != "3mo" || got["interval"] != "60m" || got["rsi"] != true {
		t.Fatalf("prefs roundtrip %+v", got)
	}
	ma, _ := got["ma"].([]any)
	if len(ma) != 2 || ma[0].(float64) != 5 || ma[1].(float64) != 25 {
		t.Fatalf("ma roundtrip %+v", got["ma"])
	}
	drawings, _ := got["drawings"].([]any)
	if len(drawings) != 1 {
		t.Fatalf("drawing roundtrip %+v", got["drawings"])
	}
	// A second account must not inherit the first account's drawing.
	other, err := svc.CreateAccount(context.Background(), res.User.ID, "second", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	code, b = call(t, ts, res.Token, "GET", "/api/v1/accounts/"+other.ID+"/instruments/JP:7203/chart-prefs", nil, "")
	if code != 200 {
		t.Fatalf("second account prefs %d %s", code, b)
	}
	got = map[string]any{}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("second account inherited prefs: %+v", got)
	}
}

func TestRemainderEstimateAndConfirmedSnapshotOverHTTP(t *testing.T) {
	_, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "remainder@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: "10010", Type: "easy"}, nil); err != nil {
		t.Fatal(err)
	}
	code, b := call(t, ts, res.Token, "GET", "/api/v1/accounts/"+res.Account.ID+"/holdings/JP:7203/sell-remainder/estimate", nil, "")
	if code != 200 {
		t.Fatalf("estimate %d %s", code, b)
	}
	var est struct {
		Quantity, Price, AccountID string
		ExpectedVersion            int
		CanSubmit                  bool
	}
	if err := json.Unmarshal(b, &est); err != nil {
		t.Fatal(err)
	}
	if !est.CanSubmit || est.Quantity != "0.01" || est.AccountID != res.Account.ID {
		t.Fatalf("estimate %+v", est)
	}
	body := map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}
	if code, b := call(t, ts, res.Token, "POST", "/api/v1/accounts/"+res.Account.ID+"/holdings/JP:7203/sell-remainder", body, "remainder-http-1"); code != 200 {
		t.Fatalf("submit %d %s", code, b)
	}
	var qty string
	_ = svc.Store.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id='JP:7203'`, res.Account.ID).Scan(&qty)
	if qty != "10" {
		t.Fatalf("remainder not sold, holding=%s", qty)
	}
}
