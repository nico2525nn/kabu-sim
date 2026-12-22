package httpapi_test

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

func TestStorageFailuresAreNotReportedAsSuccess(t *testing.T) {
	st, err := storage.Open(t.TempDir() + "/http.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := application.New(st, nil)
	svc.BcryptCost = 4
	ts := httptest.NewServer(httpapi.New(svc, httpapi.Config{Version: "test"}, nil).Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	h := &harness{t: t, server: ts, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
	account := h.register("failure@example.com")

	// Logout must not claim success while the session still works.
	if _, err := st.DB.Exec(`CREATE TRIGGER no_revoke BEFORE UPDATE OF revoked_at ON sessions BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := h.req(http.MethodPost, "/api/v1/auth/logout", nil, nil); status != 500 {
		t.Fatalf("logout = %d %s; want 500", status, body)
	}
	if status, _, _ := h.req(http.MethodGet, "/api/v1/auth/me", nil, nil); status != 200 {
		t.Fatalf("me = %d; the session cookie must be kept for a retry", status)
	}

	// An unreadable idempotency record is not a new command.
	if _, err := st.DB.Exec(`ALTER TABLE idempotency_keys RENAME TO idempotency_gone`); err != nil {
		t.Fatal(err)
	}
	status, body, _ := h.req(http.MethodPost, "/api/v1/accounts/"+account+"/deposits", map[string]any{"amount": "1", "currency": "JPY"},
		map[string]string{"Idempotency-Key": "k1"})
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE kind='DEPOSIT'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if status != 500 || n != 0 {
		t.Fatalf("deposit = %d %s, entries = %d; want 500 and no deposit", status, body, n)
	}
}
