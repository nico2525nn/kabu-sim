package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type remainderCommitFixture struct {
	store     *storage.Store
	svc       *application.Service
	ts        *httptest.Server
	token     string
	accountID string
	path      string
	command   map[string]any
}

func newRemainderCommitFixture(t *testing.T) *remainderCommitFixture {
	t.Helper()
	_, svc, ts, _, _ := durableSetup(t)
	t.Cleanup(ts.Close)
	res, err := svc.Register(context.Background(), application.RegisterInput{
		Email: "r9-extra@example.com", Password: "correct horse battery", Mode: rules.Easy, InitialFunds: "2000000",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.PlaceEasy(context.Background(), res.User.ID, application.OrderInput{
		AccountID: res.Account.ID, InstrumentID: "JP:7203", Side: "BUY", AmountJPY: "10010", Type: "easy",
	}, nil); err != nil {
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
	return &remainderCommitFixture{
		store: svc.Store, svc: svc, ts: ts, token: res.Token, accountID: res.Account.ID, path: path,
		command: map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion},
	}
}

func (f *remainderCommitFixture) runWithMutation(t *testing.T, mutate func()) (int, []byte) {
	t.Helper()
	reached, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	originalNow := f.svc.Now
	f.svc.Now = func() time.Time {
		if first.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
		return originalNow()
	}
	defer func() { f.svc.Now = originalNow }()

	done := make(chan struct{})
	var code int
	var body []byte
	go func() {
		defer close(done)
		code, body = call(t, f.ts, f.token, http.MethodPost, f.path, f.command, "r9-extra")
	}()
	select {
	case <-reached:
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach commit boundary")
	}
	mutate()
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("remainder did not complete")
	}
	return code, body
}

func (f *remainderCommitFixture) holdingQuantity(t *testing.T) string {
	t.Helper()
	var qty string
	if err := f.store.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id='JP:7203'`, f.accountID).Scan(&qty); err != nil {
		t.Fatal(err)
	}
	return qty
}

func (f *remainderCommitFixture) cashJPY(t *testing.T) string {
	t.Helper()
	var cash string
	if err := f.store.DB.QueryRow(`SELECT COALESCE((SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'),'0')`, f.accountID).Scan(&cash); err != nil {
		t.Fatal(err)
	}
	return cash
}

func (f *remainderCommitFixture) sellOrders(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM orders WHERE account_id=? AND side='SELL'`, f.accountID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A quote update between confirmation and the transaction must be rejected as
// PRICE_CHANGED; the stale snapshot may not sell at either price.
func TestRemainderQuoteMustBeCheckedAtCommit(t *testing.T) {
	f := newRemainderCommitFixture(t)
	beforeQty, beforeCash := f.holdingQuantity(t), f.cashJPY(t)
	code, body := f.runWithMutation(t, func() {
		now := f.store.Now()
		if err := f.store.UpsertQuote(context.Background(), storage.Quote{
			InstrumentID: "JP:7203", Price: decimal.NewFromInt(900), Currency: money.JPY,
			MarketTime: now, ProviderTime: now.Add(time.Minute), ReceivedAt: now, Source: "test", PriceBasis: "TRADED",
		}, "{}"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 409 || !strings.Contains(string(body), "PRICE_CHANGED") {
		t.Fatalf("expected PRICE_CHANGED 409, got %d %s", code, body)
	}
	if qty := f.holdingQuantity(t); qty != beforeQty || f.cashJPY(t) != beforeCash || f.sellOrders(t) != 0 {
		t.Fatalf("stale quote executed: qty%s cash%s sells%d (want %s/%s/0)", qty, f.cashJPY(t), f.sellOrders(t), beforeQty, beforeCash)
	}
}

// A small move does not stop the sale, which fills at the latest price.
func TestRemainderFillsAtTheLatestPriceAfterASmallMove(t *testing.T) {
	f := newRemainderCommitFixture(t)
	quote, err := f.store.Quote(context.Background(), "JP:7203")
	if err != nil {
		t.Fatal(err)
	}
	quote.Price = quote.Price.Mul(decimal.RequireFromString("1.004"))
	code, body := f.runWithMutation(t, func() {
		if err := f.store.UpsertQuote(context.Background(), quote, "{}"); err != nil {
			t.Fatal(err)
		}
	})
	if code != 200 || !strings.Contains(string(body), `"price":"`+quote.Price.String()+`"`) {
		t.Fatalf("want a fill at %s, got %d %s", quote.Price, code, body)
	}
}

// A holding change between confirmation and the transaction must be rejected
// even when the account version was not bumped (as ordinary trades do).
func TestRemainderQuantityMustBeCheckedAtCommit(t *testing.T) {
	f := newRemainderCommitFixture(t)
	beforeCash := f.cashJPY(t)
	code, body := f.runWithMutation(t, func() {
		if _, err := f.store.DB.Exec(`UPDATE holdings SET quantity='20.03' WHERE account_id=? AND instrument_id='JP:7203'`, f.accountID); err != nil {
			t.Fatal(err)
		}
	})
	if code != 409 || !strings.Contains(string(body), "QUANTITY_CHANGED") {
		t.Fatalf("expected QUANTITY_CHANGED 409, got %d %s", code, body)
	}
	if qty := f.holdingQuantity(t); qty != "20.03" || f.cashJPY(t) != beforeCash || f.sellOrders(t) != 0 {
		t.Fatalf("stale quantity executed: qty%s cash%s sells%d (want 20.03/%s/0)", qty, f.cashJPY(t), f.sellOrders(t), beforeCash)
	}
}
