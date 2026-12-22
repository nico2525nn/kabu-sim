package httpapi_test

import (
	"context"
	"encoding/json"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/rules"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// The clock barrier schedules a normal second command after confirmation
// validation but before the remainder transaction, without changing its body.
func TestRemainderVersionMustBeCheckedAtCommit(t *testing.T) {
	_, svc, ts, _, _ := durableSetup(t)
	defer ts.Close()
	res, err := svc.Register(context.Background(), application.RegisterInput{Email: "r9@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000"})
	if err != nil {
		t.Fatal(err)
	}
	buy := func(amount string) error {
		_, _, _, err := svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: amount, Type: "easy"}, nil)
		return err
	}
	if err := buy("10010"); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/accounts/" + res.Account.ID + "/holdings/JP:7203/sell-remainder"
	code, body := call(t, ts, res.Token, http.MethodGet, path+"/estimate", nil, "")
	if code != 200 {
		t.Fatalf("estimate %d %s", code, body)
	}
	var est struct {
		Quantity, Price string
		ExpectedVersion int
	}
	if err := json.Unmarshal(body, &est); err != nil {
		t.Fatal(err)
	}
	command := map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}
	reached, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	originalNow := svc.Now
	svc.Now = func() time.Time {
		if first.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
		return originalNow()
	}
	done := make(chan struct{})
	var resultCode int
	var resultBody []byte
	go func() {
		defer close(done)
		resultCode, resultBody = call(t, ts, res.Token, http.MethodPost, path, command, "r9-concurrent")
	}()
	select {
	case <-reached:
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach commit boundary")
	}
	if err := buy("10020"); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("remainder did not complete")
	}
	var qty string
	_ = svc.Store.DB.QueryRow("SELECT quantity FROM holdings WHERE account_id=?", res.Account.ID).Scan(&qty)
	if resultCode != 409 || qty != "20.03" {
		t.Fatalf("expected VERSION_CONFLICT and unchanged20.03 after concurrent buy, got status%d qty%s body%s", resultCode, qty, resultBody)
	}
}
