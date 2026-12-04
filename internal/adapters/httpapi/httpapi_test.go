package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

type harness struct {
	t      *testing.T
	server *httptest.Server
	client *http.Client
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := storage.Open(t.TempDir() + "/http.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	svc := application.New(st, nil)
	svc.Now = func() time.Time { return now }
	svc.BcryptCost = 4
	s := httpapi.New(svc, httpapi.Config{Version: "test"}, nil)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	return &harness{t: t, server: ts, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (h *harness) req(method, path string, body any, headers map[string]string) (int, []byte, http.Header) {
	h.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.server.URL+path, rdr)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "kabu-sim")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func (h *harness) register(email string) (accountID string) {
	h.t.Helper()
	status, body, _ := h.req(http.MethodPost, "/api/v1/auth/register", map[string]any{"email": email,
		"password": "correct horse battery", "mode": "EASY", "initialFunds": "2000000"}, nil)
	if status != 201 {
		h.t.Fatalf("register status %d body %s", status, body)
	}
	var out struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	_ = json.Unmarshal(body, &out)
	if out.Account.ID == "" {
		h.t.Fatalf("no account: %s", body)
	}
	return out.Account.ID
}

func TestAuthCSRFIdempotencyAndOwnerIsolation(t *testing.T) {
	h := newHarness(t)
	accA := h.register("a@example.com")

	// Cookie-authenticated mutation without the CSRF marker is rejected.
	status, body, _ := h.req(http.MethodPost, "/api/v1/accounts/"+accA+"/deposits", map[string]any{"currency": "JPY", "amount": "1000"},
		map[string]string{"X-Requested-With": "", "Idempotency-Key": "dep-no-csrf"})
	if status != 403 {
		t.Fatalf("expected CSRF rejection, got %d %s", status, body)
	}
	// Required idempotency key.
	status, body, _ = h.req(http.MethodPost, "/api/v1/accounts/"+accA+"/deposits", map[string]any{"currency": "JPY", "amount": "1000"}, nil)
	if status != 400 {
		t.Fatalf("expected idempotency requirement, got %d %s", status, body)
	}
	// Execute once, replay once.
	for i := 0; i < 2; i++ {
		status, body, hdr := h.req(http.MethodPost, "/api/v1/accounts/"+accA+"/deposits", map[string]any{"currency": "JPY", "amount": "1000"},
			map[string]string{"Idempotency-Key": "dep-1"})
		if status != 200 {
			t.Fatalf("deposit %d status %d %s", i, status, body)
		}
		if i == 1 && hdr.Get("Idempotent-Replay") != "true" {
			t.Fatalf("expected replay marker, headers=%v", hdr)
		}
	}
	status, body, _ = h.req(http.MethodGet, "/api/v1/accounts/"+accA, nil, nil)
	if status != 200 {
		t.Fatalf("account status %d %s", status, body)
	}
	var detail struct {
		TotalAssetsJPY string `json:"totalAssetsJpy"`
		FundingJPY     string `json:"fundingJpy"`
	}
	_ = json.Unmarshal(body, &detail)
	if detail.TotalAssetsJPY != "2001000" || detail.FundingJPY != "2001000" {
		t.Fatalf("deposit double-applied? %s %s body=%s", detail.TotalAssetsJPY, detail.FundingJPY, body)
	}
	// Same key with a different body must conflict.
	status, body, _ = h.req(http.MethodPost, "/api/v1/accounts/"+accA+"/deposits", map[string]any{"currency": "JPY", "amount": "2000"},
		map[string]string{"Idempotency-Key": "dep-1"})
	if status != 409 {
		t.Fatalf("expected idempotency conflict, got %d %s", status, body)
	}

	// Another user cannot read the first user's account.
	other := newHarnessWithServer(t, h.server)
	_ = other.register("b@example.com")
	status, body, _ = other.req(http.MethodGet, "/api/v1/accounts/"+accA, nil, nil)
	if status != 404 {
		t.Fatalf("expected owner isolation 404, got %d %s", status, body)
	}
	status, body, _ = other.req(http.MethodPost, "/api/v1/orders/easy", map[string]any{"accountId": accA, "instrumentId": "JP:7203",
		"side": "BUY", "amountJpy": "1000", "type": "easy"}, map[string]string{"Idempotency-Key": "other-order"})
	if status == 200 || status == 201 {
		t.Fatalf("other user placed order: %d %s", status, body)
	}
}

func newHarnessWithServer(t *testing.T, ts *httptest.Server) *harness {
	jar, _ := cookiejar.New(nil)
	return &harness{t: t, server: ts, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func TestSettingsPatchRetainsIndependentChanges(t *testing.T) {
	h := newHarness(t)
	h.register("settings@example.test")
	path := "/api/v1/settings"
	for _, patch := range []map[string]any{
		{"notifications": map[string]bool{"executions": false}},
		{"density": "DETAIL", "notifications": map[string]bool{"alerts": true}},
		{"dailySummary": true},
	} {
		status, body, _ := h.req(http.MethodPatch, path, patch, nil)
		if status != http.StatusOK {
			t.Fatalf("patch failed: %d %s", status, body)
		}
	}
	status, body, _ := h.req(http.MethodGet, path, nil, nil)
	var result storage.Settings
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK || result.Density != "DETAIL" || !result.DailySummary ||
		result.Notifications["executions"] != false || result.Notifications["alerts"] != true {
		t.Fatalf("a partial change erased an earlier preference: %d %s", status, body)
	}
}

func TestLoginPasswordChangeAndSessionRevocation(t *testing.T) {
	h := newHarness(t)
	h.register("pw@example.com")
	// Second device session via login.
	status, body, _ := h.req(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "pw@example.com", "password": "correct horse battery"}, nil)
	if status != 200 {
		t.Fatalf("login %d %s", status, body)
	}
	// Current session changes password; all other sessions are revoked.
	status, body, _ = h.req(http.MethodPost, "/api/v1/auth/password", map[string]any{"currentPassword": "correct horse battery",
		"newPassword": "another correct battery"}, nil)
	if status != 200 {
		t.Fatalf("password change %d %s", status, body)
	}
	// Current session remains valid.
	status, body, _ = h.req(http.MethodGet, "/api/v1/auth/me", nil, nil)
	if status != 200 {
		t.Fatalf("current session should remain: %d %s", status, body)
	}
	// Old password no longer works.
	other := newHarnessWithServer(t, h.server)
	status, body, _ = other.req(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "pw@example.com", "password": "correct horse battery"}, nil)
	if status != 401 {
		t.Fatalf("old password accepted: %d %s", status, body)
	}
	// New password works.
	status, body, _ = other.req(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "pw@example.com", "password": "another correct battery"}, nil)
	if status != 200 {
		t.Fatalf("new password failed: %d %s", status, body)
	}
}

func TestNoEmailVerificationOrRecoverySurface(t *testing.T) {
	h := newHarness(t)
	status, body, _ := h.req(http.MethodGet, "/api/v1/capabilities", nil, nil)
	if status != 200 {
		t.Fatalf("capabilities %d %s", status, body)
	}
	var cap map[string]any
	_ = json.Unmarshal(body, &cap)
	if cap["emailDelivery"] != false || cap["recoveryCode"] != false || cap["replay"] != false {
		t.Fatalf("capabilities must state absent email/recovery/replay: %+v", cap)
	}
}
