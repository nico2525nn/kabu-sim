package application

import (
	"context"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// failOn makes one kind of write fail, as a full disk or a damaged table would.
func (e *testEnv) failOn(event, when string) (restore func()) {
	e.t.Helper()
	if when != "" {
		when = " WHEN " + when
	}
	if _, err := e.store.DB.Exec(`CREATE TRIGGER injected_failure BEFORE ` + event + when + ` BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		e.t.Fatal(err)
	}
	return func() {
		e.t.Helper()
		if _, err := e.store.DB.Exec(`DROP TRIGGER injected_failure`); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *testEnv) marginBuy(qty, tp, sl string) error {
	_, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY",
		Quantity: qty, Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY", TakeProfitPrice: tp, StopLossPrice: sl}, nil)
	return err
}

func TestCancelRollsBackWhenAChildCannotBeCancelled(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	parent := e.fullBuy("100", "LIMIT", "900", "1100", "800")[0]
	restore := e.failOn("UPDATE ON orders", "NEW.parent_id<>'' AND NEW.status='CANCELLED'")
	if _, err := e.svc.CancelOrder(ctx, e.user.ID, parent.ID); err == nil {
		t.Fatal("cancel succeeded while its exits stayed open")
	}
	if o, err := e.store.Order(ctx, parent.ID); err != nil || !o.Status.Open() {
		t.Fatalf("parent = %s, %v; want it still open", o.Status, err)
	}
	restore()
	if _, err := e.svc.CancelOrder(ctx, e.user.ID, parent.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMarginFillRollsBackWhenItsExitsCannotBeLinked(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	restore := e.failOn("UPDATE OF margin_position_id ON orders", "NEW.parent_id<>''")
	if err := e.marginBuy("100", "1100", "900"); err == nil {
		t.Fatal("filled an entry whose exits do not protect the position")
	}
	if ps, err := e.store.MarginPositions(context.Background(), e.acc.ID, false); err != nil || len(ps) != 0 {
		t.Fatalf("positions = %+v, %v; want none", ps, err)
	}
	restore()
	if err := e.marginBuy("100", "1100", "900"); err != nil {
		t.Fatal(err)
	}
}

func TestTransferRollsBackWhenTheMarginCallCannotMove(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if err := e.marginBuy("5000", "", ""); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "780")
	if issued, _, _, err := e.svc.checkMargin(ctx, e.acc); err != nil || issued != 1 {
		t.Fatalf("issued=%d err=%v", issued, err)
	}
	ps, err := e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions = %+v, %v", ps, err)
	}
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	restore := e.failOn("UPDATE ON margin_states", "NEW.call_status='CALL'")
	defer restore()
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Margin: []storage.TransferMargin{{PositionID: ps[0].ID, Quantity: "5000"}}}, nil); err == nil {
		t.Fatal("moved the position and dropped its margin call")
	}
	if ps, err := e.store.MarginPositions(ctx, e.acc.ID, false); err != nil || len(ps) != 1 {
		t.Fatalf("source positions = %+v, %v; want the original", ps, err)
	}
	if st, err := e.store.MarginState(ctx, e.acc.ID); err != nil || st.CallStatus != "CALL" {
		t.Fatalf("source state = %+v, %v; want the call kept", st, err)
	}
}

func TestMarginCallIsRetriedUntilTheUserIsNotified(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if err := e.marginBuy("5000", "", ""); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quoteAt(e.inst.ID, "780")
	restore := e.failOn("INSERT ON notifications", "NEW.kind='MARGIN_CALL'")
	if _, _, _, err := e.svc.checkMargin(ctx, e.acc); err == nil {
		t.Fatal("lost the margin call notice without an error")
	}
	restore()
	for range 2 {
		if _, _, _, err := e.svc.checkMargin(ctx, e.acc); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := e.svc.Notifications(ctx, e.user.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, n := range ns {
		if n.Kind == "MARGIN_CALL" {
			calls++
		}
	}
	if st, err := e.store.MarginState(ctx, e.acc.ID); err != nil || st.CallStatus != "CALL" || calls != 1 {
		t.Fatalf("state = %+v, %v; notices = %d, want 1", st, err, calls)
	}
}

func TestReadFailureIsNotShownAsAnEmptyAccount(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, err := e.store.DB.Exec(`ALTER TABLE reservations RENAME TO reservations_gone`); err != nil {
		t.Fatal(err)
	}
	if est, err := e.svc.EstimateOrder(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}); err == nil {
		t.Fatalf("estimate = %+v; want an error instead of no cash", est)
	}
	if d, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID); err == nil {
		t.Fatalf("detail = %+v; want an error instead of zero reserved cash", d)
	}
}

func TestChangeModeValuesHoldingsAtTheMarketPrice(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	e.now = e.now.Add(time.Minute)
	e.quote("1200")
	sum, err := e.svc.ChangeMode(context.Background(), e.user.ID, e.acc.ID, rules.Easy)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HoldingsValueJPY != "120000" || sum.Valuation.FallbackUsed {
		t.Fatalf("holdings = %s fallback=%v; want 120000 at the quote", sum.HoldingsValueJPY, sum.Valuation.FallbackUsed)
	}
}

func TestUnreadableCompanyCacheIsAMiss(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	if err := e.store.SaveCompany(context.Background(), e.inst.ID, []byte("{broken"), "test", e.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.Company(context.Background(), e.inst.ID)
	if err != nil || out["available"] != false {
		t.Fatalf("company = %+v, %v; want unavailable", out, err)
	}
}
