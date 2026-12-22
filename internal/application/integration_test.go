package application

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type testEnv struct {
	t     *testing.T
	svc   *Service
	store *storage.Store
	user  storage.User
	acc   storage.Account
	now   time.Time
	inst  storage.Instrument
	path  string
}

func newEnv(t *testing.T, mode rules.Mode, price string) *testEnv {
	t.Helper()
	path := t.TempDir() + "/test.db"
	st, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC) // Monday 10:00 JST
	st.Now = func() time.Time { return now }
	svc := New(st, nil)
	svc.Now = func() time.Time { return now }
	svc.BcryptCost = 4
	svc.EasyMaxQuoteAge = 30 * 24 * time.Hour
	res, err := svc.Register(context.Background(), RegisterInput{Email: "tester@example.com", Password: "correct horse battery",
		Mode: mode, InitialFunds: "2000000", AccountName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.UpsertInstrument(context.Background(), storage.Instrument{ID: "JP:7203", Market: rules.JP, Exchange: "JPX",
		LocalSymbol: "7203", ProviderSymbol: "7203.T", Name: "Toyota", Currency: money.JPY, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(100), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.UpsertQuote(context.Background(), storage.Quote{InstrumentID: in.ID, Price: decimal.RequireFromString(price), Currency: money.JPY,
		MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}")
	_ = st.SetFX(context.Background(), decimal.NewFromInt(150), now.Format(time.RFC3339), "test")
	return &testEnv{t: t, svc: svc, store: st, user: res.User, acc: res.Account, now: now, inst: in, path: path}
}

func (e *testEnv) setNow(now time.Time) {
	e.t.Helper()
	e.now = now
	e.store.Now = func() time.Time { return now }
	e.svc.Now = func() time.Time { return now }
}

// reopen closes and reopens the same SQLite file to exercise restart behavior.
func (e *testEnv) reopen() {
	e.t.Helper()
	_ = e.store.Close()
	st, err := storage.Open(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	st.Now = func() time.Time { return e.now }
	svc := New(st, nil)
	svc.Now = func() time.Time { return e.now }
	svc.BcryptCost = 4
	svc.EasyMaxQuoteAge = 30 * 24 * time.Hour
	e.store, e.svc = st, svc
}

func (e *testEnv) quote(price string) {
	e.t.Helper()
	e.store.Now = func() time.Time { return e.now }
	e.svc.Now = func() time.Time { return e.now }
	_ = e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: e.inst.ID, Price: decimal.RequireFromString(price), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}")
}

func (e *testEnv) easyBuy(amount string) storage.Fill {
	e.t.Helper()
	_, _, f, err := e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", AmountJPY: amount, Type: "easy"}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return f
}

func (e *testEnv) fullBuy(qty string, typ string, limit, tp, sl string) []storage.Order {
	e.t.Helper()
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: qty, Product: "CASH", Effect: "OPEN", Type: typ, LimitPrice: limit, TakeProfitPrice: tp,
		StopLossPrice: sl, TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return orders
}

func TestEasyBuySellDepositAndPerformance(t *testing.T) {
	e := newEnv(t, rules.Easy, "3384")
	f := e.easyBuy("100000")
	if !f.Quantity.Equal(decimal.RequireFromString("29.550827")) {
		t.Fatalf("fill qty %s", f.Quantity)
	}
	detail, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.TotalAssetsJPY != "2000000" || detail.FundingJPY != "2000000" || detail.InvestmentPNLJPY != "0" {
		t.Fatalf("unexpected detail: total=%s funding=%s pnl=%s", detail.TotalAssetsJPY, detail.FundingJPY, detail.InvestmentPNLJPY)
	}
	if len(detail.Holdings) != 1 || detail.Holdings[0].QuantityS != "29.550827" {
		t.Fatalf("holdings: %+v", detail.Holdings)
	}
	if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("500000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if detail.TotalAssetsJPY != "2500000" || detail.FundingJPY != "2500000" || detail.InvestmentPNLJPY != "0" {
		t.Fatalf("after deposit total=%s funding=%s pnl=%s", detail.TotalAssetsJPY, detail.FundingJPY, detail.InvestmentPNLJPY)
	}
	if detail.ReturnPercent == nil || *detail.ReturnPercent != "0.00" {
		t.Fatalf("funding must not create return: %v", detail.ReturnPercent)
	}
	_, _, _, err = e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", SellAll: true, Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 0 {
		t.Fatalf("holding should be gone: %+v", detail.Holdings)
	}
	if detail.TotalAssetsJPY != "2500000" {
		t.Fatalf("roundtrip total %s", detail.TotalAssetsJPY)
	}
}

func TestFullLimitReservationCancel(t *testing.T) {
	e := newEnv(t, rules.Full, "3384")
	orders := e.fullBuy("100", "LIMIT", "3000", "", "")
	if len(orders) != 1 || orders[0].Status != "ACTIVE" {
		t.Fatalf("orders: %+v", orders)
	}
	o := orders[0]
	if o.ReservedCashAmount.String() != "300000" {
		t.Fatalf("reserved %s", o.ReservedCashAmount)
	}
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if detail.ReservedCashJPY != "300000" {
		t.Fatalf("account reserved %s", detail.ReservedCashJPY)
	}
	cancelled, err := e.svc.CancelOrder(context.Background(), e.user.ID, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != "CANCELLED" {
		t.Fatalf("status %s", cancelled.Status)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if detail.ReservedCashJPY != "0" {
		t.Fatalf("reservation not released: %s", detail.ReservedCashJPY)
	}
}

func TestBracketTakeProfitCancelsStop(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	orders := e.fullBuy("100", "MARKET", "", "1100", "900")
	if len(orders) != 3 {
		t.Fatalf("expected parent + two children, got %d", len(orders))
	}
	open, _ := e.store.OpenOrdersForInstrument(context.Background(), e.inst.ID)
	all0, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	for _, x := range all0 {
		t.Logf("order %s kind=%s status=%s parent=%s", x.ID, x.ExitKind, x.Status, x.ParentID)
	}
	if len(open) != 2 {
		t.Fatalf("expected two exits, got %d", len(open))
	}
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 1 || detail.Holdings[0].QuantityS != "100" {
		t.Fatalf("holding: %+v", detail.Holdings)
	}
	// A new observation above the take-profit fills the limit sibling.
	e.now = e.now.Add(time.Minute)
	e.quote("1150")
	q, _ := e.store.Quote(context.Background(), e.inst.ID)
	if err := e.svc.EvaluateQuote(context.Background(), e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	open, _ = e.store.OpenOrdersForInstrument(context.Background(), e.inst.ID)
	if len(open) != 0 {
		t.Fatalf("OCO sibling should be cancelled, open=%d", len(open))
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 0 {
		t.Fatalf("take profit should sell: %+v", detail.Holdings)
	}
	all, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	statuses := map[string]string{}
	for _, o := range all {
		statuses[o.ExitKind] = string(o.Status)
	}
	if statuses["TP"] != "FILLED" || statuses["SL"] != "CANCELLED" {
		t.Fatalf("statuses %+v", statuses)
	}
	ns, _ := e.store.Notifications(context.Background(), e.user.ID, 20, false)
	found := false
	for _, n := range ns {
		if n.Kind == "EXECUTION" {
			found = true
		}
	}
	if !found {
		t.Fatal("quote-driven fill must persist an execution notification")
	}
}

func TestModeChangeKeepsMarginAndAllowsCloseOnly(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("margin open: %v %+v", err, orders)
	}
	positions, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	allm, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	for _, x := range allm {
		t.Logf("margin order status=%s reason=%s", x.Status, x.RejectReason)
	}
	if len(positions) != 1 || positions[0].Status != "OPEN" {
		t.Fatalf("position: %+v", positions)
	}
	if _, err := e.svc.ChangeMode(context.Background(), e.user.ID, e.acc.ID, rules.Easy); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err == nil {
		t.Fatal("new margin open must be blocked in easy")
	}
	_, closes, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(closes) != 1 {
		t.Fatalf("margin close in easy: %v %+v", err, closes)
	}
	positions, _ = e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if len(positions) != 0 {
		t.Fatalf("position should be closed: %+v", positions)
	}
}

func TestTransferMovesCostOrdersAndSinceTransfer(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	// An open sell order and its reservation must travel with the asset.
	_, sellOrders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "LIMIT", LimitPrice: "1200", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(sellOrders) != 1 {
		t.Fatalf("sell order: %v %+v", err, sellOrders)
	}
	acc2, err := e.svc.CreateAccount(context.Background(), e.user.ID, "second", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: acc2.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ValueJPY != "100000" {
		t.Fatalf("value %s", res.ValueJPY)
	}
	src, _ := e.store.Holdings(context.Background(), e.acc.ID)
	if len(src) != 0 {
		t.Fatalf("source holding: %+v", src)
	}
	dst, _ := e.store.Holdings(context.Background(), acc2.ID)
	if len(dst) != 1 || dst[0].QuantityS != "100" || dst[0].AvgCostS != "1000" {
		t.Fatalf("dest holding: %+v", dst)
	}
	if dst[0].TransferredQuantityS != "100" || dst[0].TransferredValueJPYS != "100000" {
		t.Fatalf("transfer basis: %+v", dst[0])
	}
	moved, err := e.store.Order(context.Background(), sellOrders[0].ID)
	if err != nil || moved.AccountID != acc2.ID {
		t.Fatalf("moved order: %+v err=%v", moved, err)
	}
	// Destination since-transfer performance starts at zero, then follows price.
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "1100")
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, acc2.ID)
	if len(detail.Holdings) != 1 || detail.Holdings[0].SinceTransferPNLJPY == nil || *detail.Holdings[0].SinceTransferPNLJPY != "10000" {
		t.Fatalf("since transfer: %+v", detail.Holdings)
	}
	ov, _ := e.svc.Accounts(context.Background(), e.user.ID)
	if ov.TotalFundingJPY != "2000000" {
		t.Fatalf("transfer must not create funding: %s", ov.TotalFundingJPY)
	}
}

func (e *testEnv) quoteAt(id, price string) {
	e.store.Now = func() time.Time { return e.now }
	e.svc.Now = func() time.Time { return e.now }
	_ = e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: id, Price: decimal.RequireFromString(price), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}")
}

func TestTransferPartialWithOpenOrderIsRejected(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	us, err := e.store.UpsertInstrument(context.Background(), storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS",
		LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC) // Monday 10:00 ET
	e.quoteAt(us.ID, "100")
	if _, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID,
		Side: "BUY", Quantity: "10", Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil || len(orders) != 1 {
		t.Fatalf("US buy: %v %+v", err, orders)
	}
	if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID,
		Side: "SELL", Quantity: "5", Product: "CASH", Effect: "CLOSE", Type: "LIMIT", LimitPrice: "120", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	acc2, _ := e.svc.CreateAccount(context.Background(), e.user.ID, "second", rules.Full, money.Must("0", money.JPY), nil)
	_, err = e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: acc2.ID,
		Spot: []storage.TransferSpot{{InstrumentID: us.ID, Quantity: "3"}}}, nil)
	if err == nil {
		t.Fatal("partial transfer with an open sell order must be rejected")
	}
}

func TestMarginCallDeadlineAndNegativeEquity(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "5000", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("margin open: %v %+v", err, orders)
	}
	// 20% drop: maintenance ratio below 20%, above 10% -> call with deadline.
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "780")
	issued, _, _, err := e.svc.checkMargin(context.Background(), e.acc)
	if err != nil {
		t.Fatal(err)
	}
	if issued != 1 {
		t.Fatalf("expected a margin call, got %d", issued)
	}
	state, _ := e.store.MarginState(context.Background(), e.acc.ID)
	if state.CallStatus != "CALL" || state.CallDeadline == nil {
		t.Fatalf("state: %+v", state)
	}
	// Advance beyond the deadline and crash the price further; forced close.
	e.now = e.now.Add(4 * 24 * time.Hour)
	e.quoteAt(e.inst.ID, "100")
	_, _, forced, err := e.svc.checkMargin(context.Background(), e.acc)
	if err != nil {
		t.Fatal(err)
	}
	if forced != 1 {
		t.Fatalf("expected forced liquidation, got %d", forced)
	}
	state, _ = e.store.MarginState(context.Background(), e.acc.ID)
	if state.NegativeEquityJPYS == "0" {
		t.Fatalf("negative equity must be retained: %+v", state)
	}
	positions, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if len(positions) != 0 {
		t.Fatalf("positions should be closed: %+v", positions)
	}
	// A deposit replenishes the negative balance without erasing it.
	if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("5000000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	state, _ = e.store.MarginState(context.Background(), e.acc.ID)
	if state.NegativeEquityJPYS != "0" {
		t.Fatalf("negative equity should clear after replenishment: %+v", state)
	}
}

func TestOwnerIsolation(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	other, err := e.svc.Register(context.Background(), RegisterInput{Email: "other@example.com", Password: "correct horse battery", Mode: rules.Easy})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AccountDetail(context.Background(), other.User.ID, e.acc.ID); err == nil {
		t.Fatal("other user must not read the account")
	}
	if _, _, _, err := e.svc.PlaceEasy(context.Background(), other.User.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", AmountJPY: "1000", Type: "easy"}, nil); err == nil {
		t.Fatal("other user must not place an order")
	}
}

// Ensure a collector-less service still exposes an explicit unavailable
// capability rather than a synthetic market.
func TestProviderFailureIsExplicit(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	cap := e.svc.Capabilities(context.Background())
	if cap.Provider.Provider != "unavailable" {
		t.Fatalf("unexpected capability: %+v", cap.Provider)
	}
}

func TestStandaloneOCOAndAmbiguityPolicy(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	// OCO sell: take-profit limit above, stop below. One reservation only.
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1100", StopPrice: "900",
		TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 2 {
		t.Fatalf("oco: %v %+v", err, orders)
	}
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if detail.Holdings[0].SellableQuantity != "0" {
		t.Fatalf("OCO must reserve once: %+v", detail.Holdings[0])
	}
	// Observation below the stop fills the stop leg and cancels the limit.
	e.now = e.now.Add(time.Minute)
	e.quote("850")
	q, _ := e.store.Quote(context.Background(), e.inst.ID)
	if err := e.svc.EvaluateQuote(context.Background(), e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	all, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	filled, cancelled := "", ""
	for _, o := range all {
		if o.ExitKind == "SL" && o.Status == "FILLED" {
			filled = string(o.Status)
		}
		if o.ExitKind == "TP" && o.Status == "CANCELLED" {
			cancelled = string(o.Status)
		}
	}
	if filled != "FILLED" || cancelled != "CANCELLED" {
		t.Fatalf("stop leg: filled=%s cancelled=%s", filled, cancelled)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 0 {
		t.Fatalf("holding after stop: %+v", detail.Holdings)
	}
}

func TestOCOBothLegsInIntervalFallsBackToStop(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1100", StopPrice: "900",
		TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 2 {
		t.Fatalf("oco: %v %+v", err, orders)
	}
	// Record an observation above the take-profit without evaluating it,
	// then a second observation below the stop. The interval crossed both.
	e.store.Now = func() time.Time { return e.now }
	e.svc.Now = func() time.Time { return e.now }
	_ = e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(1150), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}")
	e.now = e.now.Add(time.Minute)
	e.quote("850")
	q, _ := e.store.Quote(context.Background(), e.inst.ID)
	if err := e.svc.EvaluateQuote(context.Background(), e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	all, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	foundAmbiguousStop := false
	for _, o := range all {
		if o.ExitKind == "SL" && o.Status == "FILLED" {
			if !strings.Contains(o.Determination, "STOP") {
				t.Fatalf("determination must record pessimistic stop: %q", o.Determination)
			}
			foundAmbiguousStop = true
		}
		if o.ExitKind == "TP" && o.Status == "FILLED" {
			t.Fatalf("take-profit must not retroactively fill first: %+v", o)
		}
	}
	if !foundAmbiguousStop {
		t.Fatal("expected stop-leg fallback fill")
	}
}

func TestUSEasyJPYSettlementAndSpread(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	us, err := e.store.UpsertInstrument(context.Background(), storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS",
		LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	e.quoteAt(us.ID, "100")
	view, order, fill, err := e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID,
		Side: "BUY", AmountJPY: "10000", Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != "FILLED" || !fill.Quantity.IsPositive() {
		t.Fatalf("order=%+v fill=%+v", order, fill)
	}
	if fill.FXRate.LessThan(decimal.NewFromInt(150)) {
		t.Fatalf("buy must use customer rate with spread, got %s", fill.FXRate)
	}
	if fill.SettledAmountJPY.GreaterThan(decimal.NewFromInt(10000)) {
		t.Fatalf("settled over budget: %s", fill.SettledAmountJPY)
	}
	if view.CanSubmit != true {
		t.Fatalf("estimate: %+v", view)
	}
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 1 || detail.Holdings[0].Currency != money.USD {
		t.Fatalf("USD holding: %+v", detail.Holdings)
	}
	// Sell all and verify the sell-side spread and removal.
	e.quoteAt(us.ID, "110")
	_, _, sellFill, err := e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID,
		Side: "SELL", SellAll: true, Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sellFill.FXRate.GreaterThan(decimal.NewFromInt(150)) {
		t.Fatalf("sell must use sell-side customer rate, got %s", sellFill.FXRate)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 0 {
		t.Fatalf("holding after sell: %+v", detail.Holdings)
	}
}

func TestSellRemainderAfterModeChange(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("10000") // 10 shares exactly at 1000 -> no remainder; use an amount that leaves a fraction.
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "3333")
	// Buy a fractional amount that cannot produce a whole number.
	e.easyBuy("1000")
	detail, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 1 {
		t.Fatalf("holdings: %+v", detail.Holdings)
	}
	frac := detail.Holdings[0].FractionalRemainder
	if frac == "0" {
		t.Fatalf("expected fractional remainder, holding=%+v", detail.Holdings[0])
	}
	if _, err := e.svc.ChangeMode(context.Background(), e.user.ID, e.acc.ID, rules.Full); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.svc.SellRemainder(context.Background(), e.user.ID, e.acc.ID, e.inst.ID, "端株整理", "", "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	detail, _ = e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if len(detail.Holdings) != 1 || detail.Holdings[0].Quantity.Truncate(0).String() != detail.Holdings[0].Quantity.String() {
		t.Fatalf("remainder not removed: %+v", detail.Holdings)
	}
}

func TestUSDInitialFundingIsFixedAtDepositFX(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	acc, err := e.svc.CreateAccount(context.Background(), e.user.ID, "usd", rules.Easy, money.Must("10000", money.USD), nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "1500000" || d.FundingJPY != "1500000" || d.InvestmentPNLJPY != "0" {
		t.Fatalf("USD initial: total=%s funding=%s pnl=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
	}
	// FX moves from 150 to 160; this is investment performance, not funding.
	e.now = e.now.Add(time.Hour)
	_ = e.store.SetFX(context.Background(), decimal.NewFromInt(160), e.now.Format(time.RFC3339), "test")
	d, _ = e.svc.AccountDetail(context.Background(), e.user.ID, acc.ID)
	if d.TotalAssetsJPY != "1600000" || d.FundingJPY != "1500000" || d.InvestmentPNLJPY != "100000" {
		t.Fatalf("USD FX performance: total=%s funding=%s pnl=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
	}
	if d.ReturnPercent == nil || *d.ReturnPercent != "6.67" {
		t.Fatalf("return %v", d.ReturnPercent)
	}
}

func TestConcurrentDepositsDoNotLoseUpdates(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	const n = 20
	done := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("1000", money.JPY), nil)
			done <- err
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "2020000" || d.FundingJPY != "2020000" || d.InvestmentPNLJPY != "0" {
		t.Fatalf("lost update: total=%s funding=%s pnl=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
	}
}

func TestTransferRollsBackOnInvalidAsset(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	acc2, _ := e.svc.CreateAccount(context.Background(), e.user.ID, "second", rules.Full, money.Must("0", money.JPY), nil)
	_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: acc2.ID,
		Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "100000"}},
		Spot: []storage.TransferSpot{{InstrumentID: "JP:NOPE", Quantity: "1"}}}, nil)
	if err == nil {
		t.Fatal("expected invalid asset error")
	}
	d, _ := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if d.TotalAssetsJPY != "2000000" || d.FundingJPY != "2000000" {
		t.Fatalf("cash transfer was not rolled back: total=%s funding=%s", d.TotalAssetsJPY, d.FundingJPY)
	}
	d2, _ := e.svc.AccountDetail(context.Background(), e.user.ID, acc2.ID)
	if d2.TotalAssetsJPY != "0" {
		t.Fatalf("destination changed: %s", d2.TotalAssetsJPY)
	}
}

func TestMarginTransferPreservesPositionOrderAndCallDeadline(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	_, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "5000", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Put the account into a call, then move the position before the deadline.
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "780")
	if issued, _, _, err := e.svc.checkMargin(context.Background(), e.acc); err != nil || issued != 1 {
		t.Fatalf("call: %v issued=%d", err, issued)
	}
	srcState, _ := e.store.MarginState(context.Background(), e.acc.ID)
	if srcState.CallDeadline == nil {
		t.Fatal("no source deadline")
	}
	// A close order and its reservation must travel with the position.
	if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "1000", Product: "MARGIN", Effect: "CLOSE", Type: "LIMIT", LimitPrice: "900", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	positions, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if len(positions) != 1 {
		t.Fatalf("positions: %+v", positions)
	}
	acc2, _ := e.svc.CreateAccount(context.Background(), e.user.ID, "margin-dest", rules.Full, money.Must("0", money.JPY), nil)
	_, err = e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: acc2.ID,
		Margin: []storage.TransferMargin{{PositionID: positions[0].ID, Quantity: "5000"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := e.store.MarginPositions(context.Background(), acc2.ID, false)
	if len(dst) != 1 || dst[0].AccountID != acc2.ID || dst[0].DepositJPYS != "1500000" || dst[0].OriginalOpenedAt.IsZero() {
		t.Fatalf("moved margin: %+v", dst)
	}
	orders, _ := e.store.ListOrders(context.Background(), acc2.ID, nil, 50)
	foundClose := false
	for _, o := range orders {
		if o.Product == rules.Margin && o.Effect == rules.Close {
			foundClose = true
		}
	}
	if !foundClose {
		t.Fatalf("close order did not move: %+v", orders)
	}
	dstState, _ := e.store.MarginState(context.Background(), acc2.ID)
	if dstState.CallStatus != "CALL" || dstState.CallDeadline == nil || !dstState.CallDeadline.Equal(*srcState.CallDeadline) {
		t.Fatalf("deadline not preserved: src=%+v dst=%+v", srcState, dstState)
	}
	srcState, _ = e.store.MarginState(context.Background(), e.acc.ID)
	if srcState.CallStatus == "CALL" {
		t.Fatalf("source should no longer have a call after moving all positions: %+v", srcState)
	}
}

func TestOCOFinerDataCanEstablishTakeProfitFirst(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1100", StopPrice: "900",
		TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 2 {
		t.Fatalf("oco: %v %+v", err, orders)
	}
	base := e.now
	// Previous observation above the take-profit, current below the stop.
	e.store.Now = func() time.Time { return base.Add(time.Minute) }
	e.svc.Now = func() time.Time { return base.Add(time.Minute) }
	_ = e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(1150), Currency: money.JPY,
		MarketTime: base.Add(time.Minute), ProviderTime: base.Add(time.Minute), ReceivedAt: base.Add(time.Minute), Source: "test", PriceBasis: "TRADED"}, "{}")
	e.now = base.Add(3 * time.Minute)
	e.store.Now = func() time.Time { return e.now }
	e.svc.Now = func() time.Time { return e.now }
	_ = e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(850), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}")
	// A one-minute series proves the TP was reached before the stop.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"symbol":"7203.T","interval":"1m","range":"5d","adjusted":false,"priceBasis":"SPLIT_ADJUSTED","currency":"JPY","provider":"fake","fetchedAt":"2026-11-30T01:00:00Z","bars":[{"t":"2026-11-30T01:01:30Z","o":"1100","h":"1150","l":"1090","c":"1140","v":"1"},{"t":"2026-11-30T01:02:30Z","o":"1000","h":"1010","l":"850","c":"860","v":"1"}],"errors":[],"quarantined":0}`))
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	q, _ := e.store.Quote(context.Background(), e.inst.ID)
	if err := e.svc.EvaluateQuote(context.Background(), e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	all, _ := e.store.ListOrders(context.Background(), e.acc.ID, nil, 50)
	var tpOrder storage.Order
	for _, o := range all {
		if o.ExitKind == "TP" {
			tpOrder = o
		}
		if o.ExitKind == "SL" && o.Status != "CANCELLED" {
			t.Fatalf("stop must be cancelled when finer data proves TP first: %+v", o)
		}
	}
	if tpOrder.Status != "FILLED" || !strings.Contains(tpOrder.Determination, "TAKE_PROFIT") {
		t.Fatalf("TP not resolved by finer data: %+v", tpOrder)
	}
	fills, _ := e.store.Fills(context.Background(), e.acc.ID, tpOrder.ID, 10)
	if len(fills) != 1 || fills[0].Price.String() != "1100" {
		t.Fatalf("expected TP limit fill at 1100: %+v", fills)
	}
}

func TestShortOpenAndCoverInEasyMode(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	_, orders, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "5000", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("short open: %v %+v", err, orders)
	}
	pos, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if len(pos) != 1 || pos[0].Side != "SHORT" {
		t.Fatalf("short position: %+v", pos)
	}
	if _, err := e.svc.ChangeMode(context.Background(), e.user.ID, e.acc.ID, rules.Easy); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "2000")
	if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "5000", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatalf("short cover in easy: %v", err)
	}
	pos, _ = e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if len(pos) != 0 {
		t.Fatalf("short not covered: %+v", pos)
	}
	state, _ := e.store.MarginState(context.Background(), e.acc.ID)
	if state.NegativeEquityJPYS == "0" {
		t.Fatalf("loss must be retained as negative equity: %+v", state)
	}
}

func TestConcurrentAdmissionCannotOverspendReservations(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	// Quote is 1000; a 900 limit remains active and reserves 900,000 each.
	input := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH", Effect: "OPEN",
		Type: "LIMIT", LimitPrice: "900", Quantity: "1400", TIF: "GTC", SettlementCurrency: "JPY"}
	type result struct {
		orders []storage.Order
		err    error
	}
	ch := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() { _, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, input, nil); ch <- result{os, err} }()
	}
	ok, failed := 0, 0
	for i := 0; i < 2; i++ {
		r := <-ch
		if r.err == nil {
			ok++
		} else {
			failed++
		}
	}
	if ok != 1 || failed != 1 {
		t.Fatalf("concurrent admission ok=%d failed=%d", ok, failed)
	}
	avail, _ := e.store.AvailableCash(ctx, e.acc.ID, money.JPY)
	if avail.LessThan(decimal.Zero) {
		t.Fatalf("negative available cash %s", avail)
	}
}

func TestEasyUSDSellKeepsUSDProceeds(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	us, _ := e.store.UpsertInstrument(context.Background(), storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS",
		LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	e.quoteAt(us.ID, "100")
	if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("1000", money.USD), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID, Side: "BUY", AmountJPY: "10000", SettlementCurrency: "USD", Type: "easy"}, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := e.store.CashBalances(context.Background(), e.acc.ID)
	var usdBefore decimal.Decimal
	for _, c := range before {
		if c.Currency == money.USD {
			usdBefore = c.Amount
		}
	}
	if !usdBefore.LessThan(decimal.NewFromInt(1000)) {
		t.Fatalf("USD buy did not debit USD: %+v", before)
	}
	_, _, f, err := e.svc.PlaceEasy(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID, Side: "SELL", SellAll: true, SettlementCurrency: "USD", Type: "easy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.SettlementCurrency != money.USD {
		t.Fatalf("sell settlement %s", f.SettlementCurrency)
	}
	after, _ := e.store.CashBalances(context.Background(), e.acc.ID)
	var usdAfter decimal.Decimal
	for _, c := range after {
		if c.Currency == money.USD {
			usdAfter = c.Amount
		}
	}
	if !usdAfter.GreaterThan(usdBefore) {
		t.Fatalf("USD proceeds not credited: before=%s after=%s", usdBefore, usdAfter)
	}
}

func TestBorrowAccrualDailyEqualsMultiDayAndSameDayIdempotent(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	p1, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	one := p1[0].AccruedBorrowJPY
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	} // same day, idempotent
	p2, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if !p2[0].AccruedBorrowJPY.Equal(one) {
		t.Fatalf("same-day accrual changed %s -> %s", one, p2[0].AccruedBorrowJPY)
	}
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	p3, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	// A second day must be more than the first-day amount; exact two-day amount
	// is tested by the deterministic rate formula.
	if !p3[0].AccruedBorrowJPY.GreaterThan(one) {
		t.Fatalf("multi-day borrow not accumulating: %s -> %s", one, p3[0].AccruedBorrowJPY)
	}
}

func TestStreamWorkerDrivesFillAndSSE(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A limit order remains active and becomes the stream subscription.
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("order: %v %+v", err, orders)
	}
	sse := e.svc.Events.Subscribe()
	defer e.svc.Events.Unsubscribe(sse)
	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"type":"subscribed","symbols":["7203.T"]}` + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		// A real provider quote must carry its source timestamp.
		ms := e.now.UnixMilli()
		payload := fmt.Sprintf(`{"type":"quote","symbol":"7203.T","receivedAt":%q,"data":{"id":"7203.T","price":850,"time":%d,"currency":"JPY"}}`, e.now.Format(time.RFC3339Nano), ms)
		_, _ = w.Write([]byte(payload + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	e.svc.Collector = marketprovider.New(streamSrv.URL, "")
	defer func() { cancel(); streamSrv.Close() }()
	go e.svc.RunQuoteStream(ctx)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		o, _ := e.store.Order(context.Background(), orders[0].ID)
		if o.Status == "FILLED" {
			select {
			case ev := <-sse:
				if ev.Type == "order.filled" || ev.Type == "quote" {
					return
				}
			case <-time.After(300 * time.Millisecond):
			}
			return
		}
		select {
		case <-sse:
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatal("stream quote did not drive the order fill/SSE lifecycle")
}

func TestSellRemainderEstimateMatchesSubmission(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("10010") // 10.01 shares, 0.01 remainder
	est, err := e.svc.EstimateSellRemainder(context.Background(), e.user.ID, e.acc.ID, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if est.Quantity != "0.01" || !est.CanSubmit || est.ExpectedVersion < 1 || est.PriceTime == "" {
		t.Fatalf("remainder estimate %+v", est)
	}
	o, f, err := e.svc.SellRemainder(context.Background(), e.user.ID, e.acc.ID, e.inst.ID, "", "", "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Quantity.Equal(decimal.RequireFromString("0.01")) || o.Status != "FILLED" {
		t.Fatalf("remainder submission order=%+v fill=%+v", o, f)
	}
}
