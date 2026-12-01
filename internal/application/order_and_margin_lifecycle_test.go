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
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"})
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
	_, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000000", money.JPY))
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
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"})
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
	q, _ := e.store.Quote(ctx, e.inst.ID)
	q.MarketTime = e.now.Add(-72 * time.Hour)
	q.ProviderTime = q.MarketTime
	q.Stale = true
	if err := e.store.UpsertQuote(ctx, q, "{}"); err != nil {
		t.Fatal(err)
	}
	_, _, fs, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH", Type: "MARKET", Quantity: "100"})
	if err != nil {
		return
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
	_, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000", money.USD))
	if err != nil {
		t.Fatal(err)
	}
	est, _, f, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: in.ID, Side: "BUY", AmountJPY: "10000", SettlementCurrency: "USD"})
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
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"})
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	p := ps[0]
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY))
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: p.ID, Quantity: "1000"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: dst.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", Quantity: "500", MarginPositionID: p.ID})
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
	_, a, _, err := e.svc.PlaceFull(ctx, e.user.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, input)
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
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"})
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
	_, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "LIMIT", LimitPrice: "1000", Quantity: "1000"})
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
