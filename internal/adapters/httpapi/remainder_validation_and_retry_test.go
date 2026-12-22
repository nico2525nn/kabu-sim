package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/rules"
)

func TestAndroidEmptyRemainderBodySellsChangedQuantity(t *testing.T) {
	_, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "r8@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	buy := func(amount string) {
		_, _, _, err := svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: amount, Type: "easy"}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	buy("10010")
	path := "/api/v1/accounts/" + res.Account.ID + "/holdings/JP:7203/sell-remainder"
	code, b := call(t, ts, res.Token, "GET", path+"/estimate", nil, "")
	if code != 200 {
		t.Fatalf("estimate %d %s", code, b)
	}
	buy("10020")
	code, b = call(t, ts, res.Token, "POST", path, map[string]any{}, "android-empty")
	var qty string
	_ = svc.Store.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=?`, res.Account.ID).Scan(&qty)
	if code < 400 || qty != "20.03" {
		t.Fatalf("expected reject missing confirmed snapshot and keep20.03; got status%d qty%s body%s", code, qty, b)
	}
}

type interruptedResponseWriter struct{ *httptest.ResponseRecorder }

func (w *interruptedResponseWriter) WriteHeader(code int) {
	panic("connection lost after commit, before response")
}

func TestRemainderResponseLossMustKeepDurableReplay(t *testing.T) {
	_, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "durable-r8@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: "10010", Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/accounts/" + res.Account.ID + "/holdings/JP:7203/sell-remainder"
	_, b := call(t, ts, res.Token, "GET", path+"/estimate", nil, "")
	var est struct {
		Quantity, Price string
		ExpectedVersion int
	}
	if err := json.Unmarshal(b, &est); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+res.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "response-loss-r8")
	handler := httpapi.New(svc, httpapi.Config{}, nil).Handler()
	func() {
		defer func() { _ = recover() }()
		handler.ServeHTTP(&interruptedResponseWriter{httptest.NewRecorder()}, req)
	}()
	var qty string
	_ = svc.Store.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=?`, res.Account.ID).Scan(&qty)
	if qty != "10" {
		t.Fatalf("setup did not commit sale: %s", qty)
	}
	if _, found, err := svc.Store.Idempotency(context.Background(), res.User.ID, "response-loss-r8"); err != nil || !found {
		t.Fatalf("sale committed but durable command response missing: found=%v err=%v", found, err)
	}
	code, b := call(t, ts, res.Token, "POST", path, body, "response-loss-r8")
	if code != 200 {
		t.Fatalf("expected exact successful replay after unknown result, got %d %s", code, b)
	}
}

func TestMalformedRemainderMustNotExecute(t *testing.T) {
	_, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "malformed-r8@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: "10010", Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/accounts/"+res.Account.ID+"/holdings/JP:7203/sell-remainder", strings.NewReader(`{"quantity":`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+res.Token)
	req.Header.Set("Idempotency-Key", "malformed-r8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var qty string
	_ = svc.Store.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=?`, res.Account.ID).Scan(&qty)
	if qty != "10.01" {
		t.Fatalf("expected invalid JSON has no financial side effect, got status%d holding%s (expected10.01)", resp.StatusCode, qty)
	}
}
