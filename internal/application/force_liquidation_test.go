package application

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"strings"
)

func TestForceLiquidationCancelsPositionCloseOrdersAndFillsRemainder(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()

	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	positions, err := e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil || len(positions) != 1 {
		t.Fatalf("positions=%d err=%v", len(positions), err)
	}
	p := positions[0]

	// An open OCO close order reserves the whole position. The forced sale must
	// cancel both legs before it can close the remainder.
	_, closeOrders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Product: "MARGIN", Effect: "CLOSE", Type: "OCO", Quantity: "1000", LimitPrice: "1100", StopPrice: "900",
		TIF: "DAY", MarginPositionID: p.ID}, nil)
	if err != nil || len(closeOrders) != 2 {
		t.Fatalf("OCO close orders=%d err=%v", len(closeOrders), err)
	}
	var reserved decimal.Decimal
	if err := e.store.Tx(ctx, func(tx *sql.Tx) error {
		var rerr error
		reserved, rerr = e.store.ReservedPositionTx(ctx, tx, p.ID)
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if !reserved.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("reserved=%s", reserved)
	}

	// A cash sell order is unrelated to this margin position and must survive.
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "MARKET", Quantity: "100"}, nil); err != nil {
		t.Fatal(err)
	}
	_, cashSells, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Product: "CASH", Effect: "CLOSE", Type: "LIMIT", Quantity: "100", LimitPrice: "1200", TIF: "DAY"}, nil)
	if err != nil || len(cashSells) != 1 {
		t.Fatalf("cash sell=%d err=%v", len(cashSells), err)
	}

	e.quote("700")
	n, err := e.svc.forceLiquidate(ctx, e.acc, "EMERGENCY")
	if err != nil || n != 1 {
		t.Fatalf("forced=%d err=%v", n, err)
	}
	positions, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 0 {
		t.Fatalf("position remains: %+v", positions)
	}
	for _, o := range closeOrders {
		fresh, err := e.store.Order(ctx, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.Status != "CANCELLED" {
			t.Fatalf("close order %s status=%s", fresh.ID, fresh.Status)
		}
	}
	cashSell, err := e.store.Order(ctx, cashSells[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if cashSell.Status != "ACTIVE" {
		t.Fatalf("unrelated cash sell was changed: %s", cashSell.Status)
	}
	all, err := e.store.ListOrders(ctx, e.acc.ID, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	var forced *storage.Order
	for i := range all {
		if all[i].Memo == "forced liquidation" {
			forced = &all[i]
			break
		}
	}
	if forced == nil || forced.Status != "FILLED" || !forced.Quantity.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("forced order=%+v", forced)
	}
	if err := e.store.Tx(ctx, func(tx *sql.Tx) error {
		var rerr error
		reserved, rerr = e.store.ReservedPositionTx(ctx, tx, p.ID)
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if reserved.IsPositive() {
		t.Fatalf("reservation remains after liquidation: %s", reserved)
	}
}

func TestForceLiquidationFailureRollsBackCloseOrderCancellationAndKeepsCall(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	positions, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	p := positions[0]
	_, closeOrders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Product: "MARGIN", Effect: "CLOSE", Type: "OCO", Quantity: "1000", LimitPrice: "1100", StopPrice: "900",
		TIF: "DAY", MarginPositionID: p.ID}, nil)
	if err != nil || len(closeOrders) != 2 {
		t.Fatalf("OCO close orders=%d err=%v", len(closeOrders), err)
	}
	deadline := e.now.Add(-time.Minute)
	if err := e.store.AddMarginCall(ctx, e.acc.ID, "test", "JP", deadline); err != nil {
		t.Fatal(err)
	}
	// Make the authoritative quote ineligible without touching the orders.
	if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(850), Currency: p.Currency,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now,
		Source: "test", PriceBasis: "TRADED", Stale: true}, "{}"); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.forceLiquidate(ctx, e.acc, "DEADLINE")
	if err == nil || n != 0 {
		t.Fatalf("stale quote must be reported: n=%d err=%v", n, err)
	}
	positions, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 1 {
		t.Fatalf("position should remain after rollback: %+v", positions)
	}
	for _, o := range closeOrders {
		fresh, _ := e.store.Order(ctx, o.ID)
		if fresh.Status != "ACTIVE" {
			t.Fatalf("close order %s was not rolled back: %s", fresh.ID, fresh.Status)
		}
	}
	var reserved decimal.Decimal
	if err := e.store.Tx(ctx, func(tx *sql.Tx) error {
		var rerr error
		reserved, rerr = e.store.ReservedPositionTx(ctx, tx, p.ID)
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if !reserved.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("reservation not rolled back: %s", reserved)
	}
	state, _ := e.store.MarginState(ctx, e.acc.ID)
	if state.CallStatus != "CALL" || state.CallDeadline == nil || !state.CallDeadline.Equal(deadline) {
		t.Fatalf("margin call/deadline not preserved: %+v", state)
	}
}

func TestMarginCheckJPOnlyDoesNotRequireUSDJPY(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB.ExecContext(ctx, "DELETE FROM quotes WHERE instrument_id='FX:USDJPY'"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quote("850")
	if _, _, _, err := e.svc.checkMargin(ctx, e.acc); err != nil {
		t.Fatalf("JP-only margin check must not require USDJPY: %v", err)
	}
	state, _ := e.store.MarginState(ctx, e.acc.ID)
	if state.CallStatus != "CALL" {
		t.Fatalf("JP-only maintenance must still issue call: %+v", state)
	}
}

func TestForceLiquidationContinuesEligiblePositionWhenAnotherQuoteIsIneligible(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	second, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "JP:7204", Market: rules.JP, Exchange: "JPX",
		LocalSymbol: "7204", ProviderSymbol: "7204.T", Name: "Second", Currency: money.JPY, QuoteType: "EQUITY",
		LotSize: decimal.NewFromInt(100), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: second.ID, Price: decimal.NewFromInt(1000), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
	for _, instrumentID := range []string{e.inst.ID, second.ID} {
		if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: instrumentID,
			Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Emergency starts without a prior CALL; the partial-fill marker itself
	// must establish the CALL state needed for continuation.
	e.quote("300")
	// Keep the second quote ineligible while leaving its price available for
	// the account-level risk assessment.
	if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: second.ID, Price: decimal.NewFromInt(1000), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED", Stale: true}, "{}"); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.forceLiquidate(ctx, e.acc, "EMERGENCY")
	if n != 1 || err == nil {
		t.Fatalf("eligible leg must fill while stale leg is deferred: n=%d err=%v", n, err)
	}
	positions, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 1 || positions[0].InstrumentID != second.ID {
		t.Fatalf("remaining=%+v", positions)
	}
	state, _ := e.store.MarginState(ctx, e.acc.ID)
	if state.CallStatus != "CALL" || !strings.HasPrefix(state.CallReason, "FORCED_PENDING") {
		t.Fatalf("partial forced liquidation must remain in progress: %+v", state)
	}
	// Make the closed leg eligible and healthy; the in-progress forced close
	// must still finish rather than treating the remaining position as cured.
	if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: second.ID, Price: decimal.NewFromInt(1000), Currency: money.JPY,
		MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
	_, _, forced, err := e.svc.checkMargin(ctx, e.acc)
	if err != nil || forced != 1 {
		t.Fatalf("forced continuation=%d err=%v", forced, err)
	}
	positions, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 0 {
		t.Fatalf("forced continuation left positions: %+v", positions)
	}
	state, _ = e.store.MarginState(ctx, e.acc.ID)
	if state.CallStatus != "NONE" {
		t.Fatalf("call must clear only after all positions close: %+v", state)
	}
}

func TestForceLiquidationDoesNotStartAfterQuoteOrDepositRecovery(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddMarginCall(ctx, e.acc.ID, "old breach", "JP", e.now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.quote("850")
	e.quote("1000")
	n, err := e.svc.forceLiquidate(ctx, e.acc, "DEADLINE")
	if err != nil || n != 0 {
		t.Fatalf("recovered quote must not force: n=%d err=%v", n, err)
	}
	positions, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 1 {
		t.Fatalf("recovered quote position=%d", len(positions))
	}
	e.quote("850")
	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	n, err = e.svc.forceLiquidate(ctx, e.acc, "DEADLINE")
	if err != nil || n != 0 {
		t.Fatalf("deposit recovery must not force: n=%d err=%v", n, err)
	}
	positions, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 1 {
		t.Fatalf("deposit recovery position=%d", len(positions))
	}
}

// A position whose rule version was never recorded is judged and closed under
// the current rules. The lookup used to bypass the open transaction and wait
// for the only connection forever.
func TestForceLiquidationWithUnrecordedRuleVersion(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB.Exec(`UPDATE margin_positions SET rule_version='never-recorded'`); err != nil {
		t.Fatal(err)
	}
	e.quote("700")
	if n, err := e.svc.forceLiquidate(ctx, e.acc, "EMERGENCY"); err != nil || n != 1 {
		t.Fatalf("forced = %d, %v; want 1", n, err)
	}
	positions, err := e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil || len(positions) != 0 {
		t.Fatalf("open positions = %d, %v; want none", len(positions), err)
	}
	var version string
	if err := e.store.DB.QueryRow(`SELECT rule_version FROM orders WHERE memo='forced liquidation'`).Scan(&version); err != nil || version != e.svc.Rules.Version {
		t.Fatalf("forced order rules = %q, %v; want %q", version, err, e.svc.Rules.Version)
	}
}
