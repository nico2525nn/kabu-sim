package application

import (
	"context"
	"database/sql"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestMarginCloseRechecksLotAfterTransfer(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "100"}
	_, _, fills, err := e.svc.PlaceFull(ctx, e.user.ID, in, nil)
	if err != nil || len(fills) != 1 {
		t.Fatalf("open: fills=%d err=%v", len(fills), err)
	}
	lot := fills[0].MarginPositionID
	in.Side, in.Effect, in.MarginPositionID = "SELL", "CLOSE", lot
	estimate, err := e.svc.buildEstimate(ctx, e.user.ID, in, false)
	if err != nil || !estimate.estimate.CanSubmit {
		t.Fatalf("preflight: %+v, %v", estimate.estimate.Reasons, err)
	}
	destination, err := e.svc.CreateAccount(ctx, e.user.ID, "destination", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.Transfer(ctx, storage.TransferInput{UserID: e.user.ID, FromAccountID: e.acc.ID, ToAccountID: destination.ID,
		Margin: []storage.TransferMargin{{PositionID: lot, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err = e.store.Tx(ctx, func(tx *sql.Tx) error {
		return e.svc.admitEstimateTx(ctx, tx, &estimate)
	}); err == nil {
		t.Fatal("admission accepted a lot owned by the destination")
	}
}

func TestOrdersCursorIsStableForTiedOrdersAndScopedToAccount(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	expected := make(map[string]bool)
	for i := 0; i < 5; i++ {
		order := e.fullBuy("100", "LIMIT", "900", "", "")[0]
		expected[order.ID] = true
	}
	first, next, err := e.svc.Orders(ctx, e.user.ID, e.acc.ID, nil, 2, "")
	if err != nil || len(first) != 2 || first[1].ID != next {
		t.Fatalf("first page: %d %q %v", len(first), next, err)
	}
	other, err := e.svc.CreateAccount(ctx, e.user.ID, "other", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.svc.Orders(ctx, e.user.ID, other.ID, nil, 2, next); err == nil {
		t.Fatal("cursor accepted in a different account")
	}
	for len(first) > 0 {
		for _, order := range first {
			if !expected[order.ID] {
				t.Fatalf("duplicate or foreign order %s", order.ID)
			}
			delete(expected, order.ID)
		}
		if next == "" {
			break
		}
		first, next, err = e.svc.Orders(ctx, e.user.ID, e.acc.ID, nil, 2, next)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing orders %v", expected)
	}
}

func TestDelayedBracket(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	os := e.fullBuy("100", "LIMIT", "900", "1100", "800")
	e.now = e.now.Add(time.Minute)
	e.quote("850")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	for _, o := range os {
		f, _ := e.store.Order(ctx, o.ID)
		t.Logf("kind=%s type=%s status=%s", f.ExitKind, f.Type, f.Status)
		if f.ExitKind != "" && f.Status == "CANCELLED" {
			t.Errorf("exit cancelled when parent entry filled")
		}
	}
}
func TestQueuedMarketBracket(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.now = e.now.Add(-2 * time.Hour)
	e.quote("1000")
	os := e.fullBuy("100", "MARKET", "", "1100", "900")
	e.now = e.now.Add(2 * time.Hour)
	e.quote("1000")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	e.svc.RunMaintenance(ctx)
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	parent, _ := e.store.Order(ctx, os[0].ID)
	if parent.Status != "FILLED" {
		t.Fatalf("market parent status=%s", parent.Status)
	}
}
func TestDepositCuresMarginCall(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.quote("850")
	_, _, _, err = e.svc.checkMargin(ctx, e.acc)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := e.store.MarginState(ctx, e.acc.ID)
	if st.CallStatus != "CALL" {
		t.Fatalf("expected call before deposit: %v", st)
	}
	_, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.checkMargin(ctx, e.acc)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = e.store.MarginState(ctx, e.acc.ID)
	if st.CallStatus == "CALL" {
		t.Fatal("million-yen deposit did not cure margin call")
	}
}
func TestBorrowAccumulates(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	p, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	a := p[0].AccruedBorrowJPY
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	p, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	b := p[0].AccruedBorrowJPY
	if !b.GreaterThan(a) {
		t.Fatalf("borrow fee day1=%s day2=%s", a, b)
	}
}
func TestRejectOldMarketQuote(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	q, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(31 * time.Minute))
	// A response can be recent while its event timestamp is already old.
	q.ReceivedAt = e.now
	if err := e.store.UpsertQuote(ctx, q, "{}"); err != nil {
		t.Fatal(err)
	}
	_, _, fs, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH", Type: "MARKET", Quantity: "100"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) > 0 {
		t.Fatalf("full order filled at old market timestamp=%s", fs[0].MarketTime)
	}
}
func TestEasyUSDSettlement(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	in, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: in.ID, Price: decimal.NewFromInt(100), Currency: money.USD, MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, PriceBasis: "TRADED"}, "{}")
	_, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000", money.USD), nil)
	if err != nil {
		t.Fatal(err)
	}
	est, _, f, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: in.ID, Side: "BUY", AmountJPY: "10000", SettlementCurrency: "USD"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.SettlementCurrency != money.USD {
		t.Fatalf("estimate settlement=%s actual=%s", est.SettlementCurrency, f.SettlementCurrency)
	}
}
func TestPartialCloseKeepsTransferBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	p := ps[0]
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: p.ID, Quantity: "1000"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: dst.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", Quantity: "500", MarginPositionID: p.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.AccountDetail(ctx, e.user.ID, dst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.MarginPositions[0].SinceTransferPNLJPY == nil || *d.MarginPositions[0].SinceTransferPNLJPY != "0" {
		t.Fatalf("unchanged-price partial close gives transfer pnl=%v basis=%s remaining equity=%s", d.MarginPositions[0].SinceTransferPNLJPY, d.MarginPositions[0].TransferredValueJPYS, d.MarginPositions[0].EquityJPY)
	}
}
func TestFillCannotConsumeOtherReservation(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.now = e.now.Add(-2 * time.Hour)
	e.quote("1000")
	input := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH", Type: "MARKET", Quantity: "800", TIF: "GTC"}
	_, a, _, err := e.svc.PlaceFull(ctx, e.user.ID, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(2 * time.Hour)
	e.quote("1500")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	err = e.store.Tx(ctx, func(tx *sql.Tx) error {
		o, er := e.store.OrderTx(ctx, tx, a[0].ID)
		if er != nil {
			return er
		}
		_, _, er = e.svc.fillOrderTx(ctx, tx, &o, q, "REVIEW")
		return er
	})
	if err != nil {
		return
	}
	avail, _ := e.store.AvailableCash(ctx, e.acc.ID, money.JPY)
	if avail.IsNegative() {
		t.Fatalf("other order's reservation consumed: available=%s", avail)
	}
}
func TestFailedLiquidationKeepsDeadline(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = e.store.AddMarginCall(ctx, e.acc.ID, "test", "JP", e.now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(48 * time.Hour)
	e.store.Now = func() time.Time { return e.now }
	e.svc.Now = func() time.Time { return e.now }
	if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: e.inst.ID, Price: decimal.RequireFromString("850"), Currency: e.inst.Currency,
		MarketTime: e.now.Add(-2 * time.Hour), ProviderTime: e.now.Add(-2 * time.Hour), ReceivedAt: e.now.Add(-2 * time.Hour),
		Source: "test", PriceBasis: "TRADED", Stale: true}, "{}"); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.forceLiquidate(ctx, e.acc, "DEADLINE")
	if err == nil || n != 0 {
		t.Fatalf("stale quote must be reported without a fill: n=%d err=%v", n, err)
	}
	st, _ := e.store.MarginState(ctx, e.acc.ID)
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) == 0 || st.CallStatus != "CALL" || st.CallDeadline == nil {
		t.Fatalf("failed liquidation must preserve position and call deadline: positions=%d status=%s deadline=%v", len(ps), st.CallStatus, st.CallDeadline)
	}
}
func TestOrderRuleVersionActuallyApplies(t *testing.T) {
	e := newEnv(t, rules.Full, "1100")
	ctx := context.Background()
	_, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "LIMIT", LimitPrice: "1000", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldVersion := os[0].RuleVersion
	e.svc.Rules.JP.Margin.InitialRate = decimal.RequireFromString("0.9")
	e.svc.Rules.Version = "NEXT"
	e.now = e.now.Add(time.Minute)
	e.quote("1000")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 {
		t.Fatalf("positions=%d", len(ps))
	}
	if !ps[0].DepositJPY.Equal(decimal.NewFromInt(300000)) {
		t.Fatalf("order version=%s but used new margin rate: deposit=%s", oldVersion, ps[0].DepositJPY)
	}
}
