package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

func TestAccountCreationRetryOpensOneAccount(t *testing.T) {
	st, err := storage.Open(t.TempDir() + "/http.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := application.New(st, nil)
	svc.BcryptCost = 4
	// A new server per request drops the in-memory state, as a restart would.
	var handler http.Handler
	restart := func() { handler = httpapi.New(svc, httpapi.Config{Version: "test"}, nil).Handler() }
	restart()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	h := &harness{t: t, server: ts, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
	h.register("create@example.com")
	count := func() (n int) {
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	create := func(name, key string) (int, string) {
		headers := map[string]string{}
		if key != "" {
			headers["Idempotency-Key"] = key
		}
		status, body, _ := h.req(http.MethodPost, "/api/v1/accounts", map[string]any{"name": name, "mode": "FULL", "initialFunds": "1000"}, headers)
		var out struct {
			Account struct{ ID string } `json:"account"`
		}
		_ = json.Unmarshal([]byte(body), &out)
		return status, out.Account.ID
	}
	status, first := create("second", "k1")
	if status != 201 || first == "" || count() != 2 {
		t.Fatalf("create = %d %q, accounts = %d", status, first, count())
	}
	restart()
	if status, again := create("second", "k1"); status != 201 || again != first || count() != 2 {
		t.Fatalf("retry = %d %q, accounts = %d; want the first account", status, again, count())
	}
	if status, _ := create("other", "k1"); status != 409 || count() != 2 {
		t.Fatalf("reused key = %d, accounts = %d; want 409", status, count())
	}
	// Apps up to 0.2.6 send no key.
	if status, id := create("old app", ""); status != 201 || id == first || count() != 3 {
		t.Fatalf("without key = %d, accounts = %d", status, count())
	}

	// The account and its receipt are saved together or not at all.
	if _, err := st.DB.Exec(`CREATE TRIGGER no_receipt BEFORE INSERT ON idempotency_keys BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if status, _ := create("lost", "k2"); status != 500 || count() != 3 {
		t.Fatalf("without receipt = %d, accounts = %d; want 500 and no account", status, count())
	}
}

func TestAlertRetryCreatesOneAlert(t *testing.T) {
	st, err := storage.Open(t.TempDir() + "/http.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	in, err := st.UpsertInstrument(t.Context(), storage.Instrument{Market: "JP", Exchange: "JPX", LocalSymbol: "7203", ProviderSymbol: "7203.T", Name: "Toyota", Currency: "JPY", QuoteType: "EQUITY"})
	if err != nil {
		t.Fatal(err)
	}
	svc := application.New(st, nil)
	svc.BcryptCost = 4
	ts := httptest.NewServer(httpapi.New(svc, httpapi.Config{Version: "test"}, nil).Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	h := &harness{t: t, server: ts, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
	h.register("alert@example.com")
	for range 2 {
		status, body, _ := h.req(http.MethodPost, "/api/v1/alerts", map[string]any{"instrumentId": in.ID, "condition": "ABOVE", "price": "3000"}, map[string]string{"Idempotency-Key": "a1"})
		if status != 201 {
			t.Fatalf("create alert = %d %s", status, body)
		}
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM alerts`).Scan(&n); err != nil || n != 1 {
		t.Errorf("alerts = %d, %v; want 1", n, err)
	}
	// The alert and its receipt are saved together or not at all.
	if _, err := st.DB.Exec(`CREATE TRIGGER no_receipt BEFORE INSERT ON idempotency_keys BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := h.req(http.MethodPost, "/api/v1/alerts", map[string]any{"instrumentId": in.ID, "condition": "ABOVE", "price": "4000"}, map[string]string{"Idempotency-Key": "a2"}); status != 500 {
		t.Errorf("alert without receipt = %d; want 500", status)
	}
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM alerts`).Scan(&n); err != nil || n != 1 {
		t.Errorf("alerts after a failed receipt = %d, %v; want 1", n, err)
	}
	if status, _, _ := h.req(http.MethodDelete, "/api/v1/alerts/none", nil, nil); status != 404 {
		t.Errorf("delete a missing alert = %d; want 404", status)
	}
}
