package application

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func action(id, typ, ex, pay, ratio, cash string) storage.CorporateAction {
	return storage.CorporateAction{ActionKey: id, InstrumentID: "JP:7203", ActionType: typ, ExDate: ex, PayDate: pay,
		Ratio: decimal.RequireFromString(ratio), CashAmount: decimal.RequireFromString(cash), Currency: money.JPY, Status: "VERIFIED", Source: "test"}
}

func nextDay(now time.Time) time.Time { return now.Add(24 * time.Hour) }

func totalDividendCash(t *testing.T, e *testEnv) decimal.Decimal {
	t.Helper()
	var amount string
	if err := e.store.DB.QueryRow(`SELECT COALESCE(SUM(CAST(amount AS REAL)),0) FROM ledger_entries WHERE kind='DIVIDEND' AND currency='JPY'`).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return decimal.RequireFromString(amount)
}

func accountedCash(t *testing.T, e *testEnv, actionID string) decimal.Decimal {
	t.Helper()
	var amount string
	if err := e.store.DB.QueryRow(`SELECT COALESCE(SUM(CAST(amount AS REAL)),0) FROM ledger_entries WHERE ref_id=? AND kind='DIVIDEND' AND currency='JPY'`, actionID).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return decimal.RequireFromString(amount)
}

func TestSplitAdjustsSpotMarginOrdersReservationsAndBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	if _, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1200", StopPrice: "900", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil || len(os) != 2 {
		t.Fatalf("oco: %v %+v", err, os)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	// The split goes ex on the next market-local date; all buys/orders below
	// are pre-event. Advance to the ex-date after they were accepted.
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	a, err := e.store.UpsertCorporateAction(ctx, action("split-2", "SPLIT", day, "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(before) != 1 {
		t.Fatal("holding")
	}
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n == 0 {
		t.Fatalf("split %d %v", n, err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" || hs[0].AvgCostS != "500" {
		t.Fatalf("holding after split %+v", hs)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 || ps[0].QuantityS != "200" || ps[0].EntryPriceS != "500" {
		t.Fatalf("margin after split %+v", ps)
	}
	open, _ := e.store.OpenOrdersForInstrument(ctx, e.inst.ID)
	if len(open) != 2 {
		t.Fatalf("orders %+v", open)
	}
	for _, o := range open {
		if o.QuantityS != "200" || o.ReservedQuantityS != "200" && o.ReservedQuantityS != "0" {
			t.Fatalf("order not split %+v", o)
		}
		if o.ExitKind == "TP" && o.LimitPriceS != "600" {
			t.Fatalf("tp price %s", o.LimitPriceS)
		}
		if o.ExitKind == "SL" && o.StopPriceS != "450" {
			t.Fatalf("sl price %s", o.StopPriceS)
		}
	}
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n != 0 {
		t.Fatalf("duplicate split n=%d %v", n, err)
	}
	hs, _ = e.store.Holdings(ctx, e.acc.ID)
	if hs[0].QuantityS != "200" {
		t.Fatalf("duplicate adjustment %+v", hs)
	}
}

func TestReverseSplitAndTransferredBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("reverse-2", "SPLIT", day, "", "0.5", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx, dst.ID)
	if len(hs) != 1 || hs[0].QuantityS != "50" || hs[0].AvgCostS != "2000" {
		t.Fatalf("reverse holding %+v", hs)
	}
	if hs[0].TransferredQuantityS != "50" || hs[0].TransferredValueJPYS != "100000" {
		t.Fatalf("transfer basis %+v", hs[0])
	}
}

func TestDividendRequiresVerifiedPayDateAndIsIdempotent(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	// The position was bought on Nov 30 and the dividend goes ex on Dec 1.
	// A later discovery must still snapshot the Nov 30 ownership.
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	noPay, _ := e.store.UpsertCorporateAction(ctx, action("div-nopay", "DIVIDEND", day, "", "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, noPay.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, noPay.ID); !got.IsZero() {
		t.Fatalf("unverified dividend created cash: %s", got)
	}
	var ent, qty int
	var quantity string
	_ = e.store.DB.QueryRow(`SELECT COUNT(*),COALESCE(MAX(quantity),'0') FROM corporate_action_entitlements WHERE action_id=?`, noPay.ID).Scan(&ent, &quantity)
	if ent != 1 || quantity != "100" {
		t.Fatalf("entitlement rows %d qty %s", ent, quantity)
	}
	paid, _ := e.store.UpsertCorporateAction(ctx, action("div-paid", "DIVIDEND", day, day, "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, paid.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, paid.ID); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("dividend cash %s", got)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, paid.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, paid.ID); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("dividend double applied %s", got)
	}
	_ = qty
}

func TestLateDividendAfterSellAndPartialTransferReconstructsExDateOwners(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("300", "MARKET", "", "", "")
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	// All trades occurred on Nov 30. The late announcement on Dec 1 goes ex
	// Dec 1, so source keeps 100 and destination owns the transferred 100.
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-div-partial", "DIVIDEND", day, day, "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var srcQty, dstQty string
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, e.acc.ID).Scan(&srcQty)
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, dst.ID).Scan(&dstQty)
	if srcQty != "100" || dstQty != "100" {
		t.Fatalf("ex-date entitlements source=%s dest=%s", srcQty, dstQty)
	}
	var srcCash, dstCash string
	_ = e.store.DB.QueryRow(`SELECT COALESCE(SUM(CAST(amount AS REAL)),0) FROM ledger_entries WHERE ref_id=? AND kind='DIVIDEND' AND account_id=?`, a.ID, e.acc.ID).Scan(&srcCash)
	_ = e.store.DB.QueryRow(`SELECT COALESCE(SUM(CAST(amount AS REAL)),0) FROM ledger_entries WHERE ref_id=? AND kind='DIVIDEND' AND account_id=?`, a.ID, dst.ID).Scan(&dstCash)
	if srcCash != "1000" || dstCash != "1000" {
		t.Fatalf("cash source=%s dest=%s", srcCash, dstCash)
	}
}

func TestLateDividendAfterFullTransferPaysDestinationOnly(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-div-full", "DIVIDEND", day, day, "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var ent int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, e.acc.ID).Scan(&ent)
	if ent != 0 {
		t.Fatalf("source must have no entitlement after full transfer")
	}
	var qty string
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, dst.ID).Scan(&qty)
	if qty != "100" {
		t.Fatalf("destination entitlement %s", qty)
	}
	if got := accountedCash(t, e, a.ID); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("total dividend cash %s", got)
	}
}

func TestClosedShortStillCompensatesLateDividend(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	// Open a short before the ex-date, then cover it before the provider
	// announces the dividend.
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	positions, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(positions) != 1 || positions[0].Side != "SHORT" {
		t.Fatalf("short position %+v", positions)
	}
	e.setNow(nextDay(e.now))
	e.quote("1000")
	if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Quantity: "100", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", MarginPositionID: positions[0].ID, SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	} else if len(orders) == 0 || orders[0].Status != "FILLED" {
		t.Fatalf("short cover not filled: %+v", orders)
	}
	if open, _ := e.store.MarginPositions(ctx, e.acc.ID, false); len(open) != 0 {
		t.Fatalf("short not closed %+v", open)
	}
	// The dividend went ex on Dec 1, between the opening and the cover, but is
	// only ingested on Dec 2. The short obligation must still be charged.
	e.setNow(nextDay(e.now))
	exDate := e.now.AddDate(0, 0, -1).Format("2006-01-02")
	payDate := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-div-short", "DIVIDEND", exDate, payDate, "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var qty string
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, e.acc.ID).Scan(&qty)
	if qty != "-100" {
		t.Fatalf("short entitlement %s", qty)
	}
	if got := accountedCash(t, e, a.ID); !got.Equal(decimal.NewFromInt(-1000)) {
		t.Fatalf("short dividend cash %s", got)
	}
}

func TestBuyAfterExDateGetsNoDividend(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	e.setNow(nextDay(e.now))
	e.fullBuy("100", "MARKET", "", "", "")
	a, _ := e.store.UpsertCorporateAction(ctx, action("after-ex-div", "DIVIDEND", day, e.now.Format("2006-01-02"), "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var ent int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_action_entitlements WHERE action_id=?`, a.ID).Scan(&ent)
	if ent != 0 {
		t.Fatalf("post-ex-date buyer received %d entitlements", ent)
	}
	if got := accountedCash(t, e, a.ID); !got.IsZero() {
		t.Fatalf("post-ex-date buyer cash %s", got)
	}
}

func TestSplitDividendOrderingRestartAndIdempotency(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	split, _ := e.store.UpsertCorporateAction(ctx, action("split-before-div", "SPLIT", day, "", "2", "0"))
	div, _ := e.store.UpsertCorporateAction(ctx, action("div-after-split", "DIVIDEND", day, day, "1", "5"))
	// Apply the dividend first: the snapshot must still include the split that
	// has the same ex-date, yielding 200 shares rather than 100.
	if _, err := e.store.ApplyCorporateAction(ctx, div.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, div.ID); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("split-adjusted dividend cash %s", got)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, split.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("split holding %+v", hs)
	}
	// Restart and replay both actions. Balances, entitlements and cash must not
	// change.
	e.reopen()
	if _, err := e.store.ApplyCorporateAction(ctx, div.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, split.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, div.ID); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("restart double dividend %s", got)
	}
	hs, _ = e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("restart split holding %+v", hs)
	}
}

func TestDividendAmountCorrectionBeforePayUsesLatestVersion(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	original, _ := e.store.UpsertCorporateAction(ctx, action("div-revised", "DIVIDEND", day, "", "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, original.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, original.ID); !got.IsZero() {
		t.Fatalf("unverified dividend paid early %s", got)
	}
	revised, _ := e.store.UpsertCorporateAction(ctx, action("div-revised", "DIVIDEND", day, day, "1", "20"))
	if revised.ID != original.ID {
		t.Fatalf("correction created a new action: %s vs %s", revised.ID, original.ID)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, revised.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountedCash(t, e, revised.ID); !got.Equal(decimal.NewFromInt(2000)) {
		t.Fatalf("revised dividend used stale amount: %s", got)
	}
}

func TestLateDividendAfterExDateSaleAndTransferKeepsEntitlement(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("200", "MARKET", "", "", "")
	// Ex-date is Dec 1. The sale and transfer happen during Dec 1, before the
	// provider announces the dividend on Dec 2. The start-of-ex-date snapshot
	// must still belong to the source account.
	e.setNow(nextDay(e.now))
	e.quote("1000")
	if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
		t.Fatalf("sale after ex-date: %v %+v", err, orders)
	}
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(nextDay(e.now))
	exDate := e.now.AddDate(0, 0, -1).Format("2006-01-02")
	payDate := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-div-after-ex", "DIVIDEND", exDate, payDate, "1", "10"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var srcQty, dstQty string
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, e.acc.ID).Scan(&srcQty)
	_ = e.store.DB.QueryRow(`SELECT quantity FROM corporate_action_entitlements WHERE action_id=? AND account_id=?`, a.ID, dst.ID).Scan(&dstQty)
	if srcQty != "200" || dstQty != "" {
		t.Fatalf("post-ex-date sale/transfer changed entitlement source=%s dest=%s", srcQty, dstQty)
	}
	if got := accountedCash(t, e, a.ID); !got.Equal(decimal.NewFromInt(2000)) {
		t.Fatalf("source dividend cash %s", got)
	}
}

func TestLateSplitDoesNotTouchPostEventPurchaseMarginOrOrder(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	// Move past the ex-date effective instant before creating the position.
	e.setNow(nextDay(e.now))
	e.quote("1200")
	e.fullBuy("100", "MARKET", "", "", "")
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1500", StopPrice: "900", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-after-trades", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "100" || hs[0].AvgCostS != "1200" {
		t.Fatalf("post-event cash holding was split: %+v", hs)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 || ps[0].QuantityS != "100" || ps[0].EntryPriceS != "1200" {
		t.Fatalf("post-event margin position was split: %+v", ps)
	}
	orders, _ := e.store.OpenOrdersForInstrument(ctx, e.inst.ID)
	if len(orders) != 2 {
		t.Fatalf("orders %+v", orders)
	}
	for _, o := range orders {
		if o.QuantityS != "100" || (o.LimitPriceS != "1500" && o.LimitPriceS != "0") || (o.StopPriceS != "900" && o.StopPriceS != "0") {
			t.Fatalf("post-event order was rewritten: %+v", o)
		}
	}
}

func TestLateSplitMixedPreAndPostEventLots(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	e.setNow(nextDay(e.now))
	e.quote("1200")
	e.fullBuy("100", "MARKET", "", "", "")
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx2(), action("late-split-mixed", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx2(), a.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx2(), e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "300" {
		t.Fatalf("mixed pre/post split qty: %+v", hs)
	}
	// pre 100*1000 + post 100*1200 = 220000 basis over 300 shares.
	if !hs[0].CostBasisNative.Equal(decimal.NewFromInt(220000)) {
		t.Fatalf("mixed split basis: %s", hs[0].CostBasisNativeS)
	}
	if hs[0].AvgCostS != "733.3333333333333333333333333333333333" && !hs[0].AvgCost.Equal(decimal.RequireFromString("220000").Div(decimal.NewFromInt(300))) {
		t.Fatalf("mixed split avg: %s", hs[0].AvgCostS)
	}
}

func TestLateSplitAfterPostEventSaleAndTransfer(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("200", "MARKET", "", "", "")
	e.setNow(nextDay(e.now))
	e.quote("1000")
	if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
		t.Fatalf("sale %v %+v", err, orders)
	}
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-after-sale-transfer", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	src, _ := e.store.Holdings(ctx, e.acc.ID)
	dstH, _ := e.store.Holdings(ctx, dst.ID)
	if len(src) != 1 || src[0].QuantityS != "200" || src[0].AvgCostS != "500" {
		t.Fatalf("source after late split: %+v", src)
	}
	if len(dstH) != 1 || dstH[0].QuantityS != "100" || dstH[0].AvgCostS != "500" {
		t.Fatalf("destination after late split: %+v", dstH)
	}
	if !src[0].CostBasisNative.Add(dstH[0].CostBasisNative).Equal(decimal.NewFromInt(150000)) {
		t.Fatalf("total basis source=%s dest=%s", src[0].CostBasisNativeS, dstH[0].CostBasisNativeS)
	}
}

func TestLateSplitRestartDoesNotDoubleAppliedRatio(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx2(), action("late-split-restart", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx2(), a.ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if _, err := e.store.ApplyCorporateAction(ctx2(), a.ID); err != nil {
		t.Fatal(err)
	}
	hs, _ := e.store.Holdings(ctx2(), e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("restart double split: %+v", hs)
	}
}

func ctx2() context.Context { return context.Background() }

func TestIngestedDividendAmountCorrectionBeforeAndAfterPay(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	ctx := context.Background()
	var body atomic.Value
	body.Store(`{"symbol":"7203.T","actions":[{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-10","amount":"10","currency":"JPY","source":"test"}],"provider":"test","fetchedAt":""}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/corporate-actions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	before := totalDividendCash(t, e)
	if err := e.svc.RefreshCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	if got := totalDividendCash(t, e); !got.Equal(before) {
		t.Fatalf("future payment date paid early: %s -> %s", before, got)
	}
	// Same provider event, corrected amount and a pay date that has arrived.
	body.Store(`{"symbol":"7203.T","actions":[{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-01","amount":"20","currency":"JPY","source":"test"}],"provider":"test","fetchedAt":""}`)
	if err := e.svc.RefreshCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	if got := totalDividendCash(t, e); !got.Sub(before).Equal(decimal.NewFromInt(2000)) {
		t.Fatalf("pre-pay correction total=%s want2000", got.Sub(before))
	}
	var rows int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&rows)
	if rows != 1 {
		t.Fatalf("correction created %d dividend rows", rows)
	}
}

func TestIngestedDividendCorrectionAfterPayIsFrozen(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	ctx := context.Background()
	var body atomic.Value
	body.Store(`{"symbol":"7203.T","actions":[{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-01","amount":"10","currency":"JPY","source":"test"}],"provider":"test","fetchedAt":""}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	before := totalDividendCash(t, e)
	if err := e.svc.RefreshCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	if got := totalDividendCash(t, e); !got.Sub(before).Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("initial dividend=%s want1000", got.Sub(before))
	}
	body.Store(`{"symbol":"7203.T","actions":[{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-01","amount":"20","currency":"JPY","source":"test"}],"provider":"test","fetchedAt":""}`)
	_ = e.svc.RefreshCorporateActions(ctx) // immutable correction is rejected/logged
	if got := totalDividendCash(t, e); !got.Sub(before).Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("post-pay correction double paid: delta=%s", got.Sub(before))
	}
	var amount string
	_ = e.store.DB.QueryRow(`SELECT cash_amount FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&amount)
	if amount != "10" {
		t.Fatalf("applied action amount mutated to %s", amount)
	}
}

func TestCorporateEffectiveInstantIsMarketLocalAndCannotBeBypassed(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	// US split, ex-date Monday Nov 30. 01:00 UTC is still Sunday 20:00 ET.
	in, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NASDAQ",
		LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY",
		LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.store.DB.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,quantity,avg_cost,cost_basis_native,transferred_value_jpy,transferred_quantity,currency,opened_at,updated_at)
		VALUES('us-holding',?,?,'AAPL','Apple','US','100','100','10000','0','0','USD','2026-11-20T15:00:00Z','2026-11-20T15:00:00Z')`, e.acc.ID, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.store.DB.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,created_at)
		VALUES('us-buy',?,'us-holding',?,'BUY','100','100','100','seed','seed','2026-11-20T15:00:00Z')`, e.acc.ID, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.store.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: "us-local-effective", InstrumentID: in.ID,
		ActionType: "SPLIT", ExDate: "2026-11-30", Ratio: decimal.NewFromInt(2), Currency: money.USD, Status: "VERIFIED", Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n != 0 {
		t.Fatalf("direct apply before US local ex-date: n=%d err=%v", n, err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	for _, h := range hs {
		if h.InstrumentID == in.ID && h.QuantityS != "100" {
			t.Fatalf("US holding changed on Sunday evening: %+v", h)
		}
	}
	// 06:00 UTC is Monday 01:00 ET, after the market-local effective instant.
	e.setNow(time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC))
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n == 0 {
		t.Fatalf("apply after US local ex-date: n=%d err=%v", n, err)
	}
	hs, _ = e.store.Holdings(ctx, e.acc.ID)
	for _, h := range hs {
		if h.InstrumentID == in.ID && h.QuantityS != "200" {
			t.Fatalf("US split not applied after local effective instant: %+v", h)
		}
	}
}

func TestJPBroadcastEffectiveInstantBoundary(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	ctx := context.Background()
	day := "2026-12-01" // 00:00 JST = 2026-11-30 15:00 UTC
	a, _ := e.store.UpsertCorporateAction(ctx, action("jp-effective-boundary", "SPLIT", day, "", "2", "0"))
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n != 0 {
		t.Fatalf("JP split applied before 15:00 UTC: n=%d err=%v", n, err)
	}
	hs, _ := e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "100" {
		t.Fatalf("holding changed early: %+v", hs)
	}
	e.setNow(time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC))
	if n, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil || n == 0 {
		t.Fatalf("JP split not applied after 15:00 UTC: n=%d err=%v", n, err)
	}
	hs, _ = e.store.Holdings(ctx, e.acc.ID)
	if len(hs) != 1 || hs[0].QuantityS != "200" {
		t.Fatalf("JP split result: %+v", hs)
	}
}

func openMargin200(t *testing.T, e *testEnv, side string) storage.MarginPosition {
	t.Helper()
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: side, Quantity: "200", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 {
		t.Fatalf("margin positions %+v", ps)
	}
	return ps[0]
}

func openMargin(t *testing.T, e *testEnv, side string) storage.MarginPosition {
	t.Helper()
	ctx := context.Background()
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: side, Quantity: "100", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 {
		t.Fatalf("margin positions %+v", ps)
	}
	return ps[0]
}

func TestLateSplitMarginPartialCloseReplaysEntryDepositAndRealizedPNL(t *testing.T) {
	for _, tc := range []struct {
		name, side, closeSide    string
		closePrice, wantRealized string
	}{
		{name: "long", side: "BUY", closeSide: "SELL", closePrice: "1100", wantRealized: "60000"},
		{name: "short", side: "SELL", closeSide: "BUY", closePrice: "900", wantRealized: "-40000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			ctx := context.Background()
			p := openMargin200(t, e, tc.side)
			if p.QuantityS != "200" || p.EntryPriceS != "1000" || p.DepositJPYS != "300000" {
				t.Fatalf("initial position %+v", p)
			}
			e.setNow(nextDay(e.now))
			e.quote(tc.closePrice)
			if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
				Side: tc.closeSide, Quantity: "100", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY",
				MarginPositionID: p.ID, SettlementCurrency: "JPY"}, nil); err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
				t.Fatalf("partial close %v %+v", err, orders)
			}
			day := e.now.Format("2006-01-02")
			a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-margin-"+tc.name, "SPLIT", day, "", "2", "0"))
			if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
				t.Fatal(err)
			}
			ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
			if len(ps) != 1 {
				t.Fatalf("positions after split %+v", ps)
			}
			got := ps[0]
			if got.QuantityS != "300" || got.EntryPriceS != "500" || got.DepositJPYS != "225000" {
				t.Fatalf("split-adjusted position qty/entry/deposit: %+v", got)
			}
			if got.RealizedPNLJPYS != tc.wantRealized {
				t.Fatalf("realized pnl=%s want %s", got.RealizedPNLJPYS, tc.wantRealized)
			}
			// No double application on restart.
			e.reopen()
			if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
				t.Fatal(err)
			}
			ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
			if ps[0].QuantityS != "300" || ps[0].RealizedPNLJPYS != tc.wantRealized {
				t.Fatalf("restart changed margin position %+v", ps[0])
			}
		})
	}
}

func TestLateSplitMarginAfterFullTransferAndPartialTransfer(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	p := openMargin200(t, e, "BUY")
	e.setNow(nextDay(e.now))
	e.quote("1100")
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY",
		MarginPositionID: p.ID, SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
	dst, _ := e.svc.CreateAccount(ctx, e.user.ID, "margin-dest", rules.Full, money.Must("0", money.JPY), nil)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID,
		Margin: []storage.TransferMargin{{PositionID: p.ID, Quantity: "20"}}}, nil); err != nil {
		t.Fatal(err)
	}
	day := e.now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-margin-transfer", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	src, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	dest, _ := e.store.MarginPositions(ctx, dst.ID, false)
	if len(src) != 1 || len(dest) != 1 {
		t.Fatalf("margin transfer positions src=%+v dest=%+v", src, dest)
	}
	if src[0].QuantityS != "280" || src[0].EntryPriceS != "500" || src[0].DepositJPYS != "210000" {
		t.Fatalf("source residual position %+v", src[0])
	}
	if dest[0].QuantityS != "20" || dest[0].EntryPriceS != "500" || dest[0].DepositJPYS != "15000" {
		t.Fatalf("destination post-event position %+v", dest[0])
	}
	if src[0].RealizedPNLJPYS != "60000" {
		t.Fatalf("source realized pnl %s", src[0].RealizedPNLJPYS)
	}
}

func TestMultipleLateSplitActionsRestartMargin(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	p := openMargin200(t, e, "BUY")
	e.setNow(nextDay(e.now))
	first, _ := e.store.UpsertCorporateAction(ctx, action("margin-split-a", "SPLIT", e.now.Format("2006-01-02"), "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	e.setNow(nextDay(e.now))
	second, _ := e.store.UpsertCorporateAction(ctx, action("margin-split-b", "SPLIT", e.now.Format("2006-01-02"), "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if _, err := e.store.ApplyCorporateAction(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 || ps[0].QuantityS != "800" || ps[0].EntryPriceS != "250" || ps[0].DepositJPYS != "300000" {
		t.Fatalf("multiple split result %+v", ps)
	}
	_ = p
}

func ingestCorporateJSON(t *testing.T, e *testEnv, symbol, actions string) {
	t.Helper()
	body := fmt.Sprintf(`{"symbol":%q,"actions":[%s],"provider":"test","fetchedAt":""}`, symbol, actions)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	e.svc.Collector = marketprovider.New(srv.URL, "")
	if err := e.svc.RefreshCorporateActions(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func dividendItem(extra, amount, currency string) string {
	return fmt.Sprintf(`{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-01","amount":%q,"currency":%q%s,"source":"test"}`, amount, currency, extra)
}

func TestAggregatedRegularAndSpecialDividendPaysOnce(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	before := totalDividendCash(t, e)
	actions := dividendItem("", "10", "JPY") + "," + dividendItem("", "5", "JPY")
	ingestCorporateJSON(t, e, "7203.T", actions)
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(1500)) {
		t.Fatalf("regular+special dividend total=%s want1500", got)
	}
	var rows int
	var cash string
	_ = e.store.DB.QueryRow(`SELECT COUNT(*),MAX(cash_amount) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&rows, &cash)
	if rows != 1 || cash != "15" {
		t.Fatalf("canonical aggregate rows=%d cash=%s", rows, cash)
	}
	// Re-ingesting the same provider payload must not pay twice.
	ingestCorporateJSON(t, e, "7203.T", actions)
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(1500)) {
		t.Fatalf("duplicate ingestion paid twice: %s", got)
	}
}

func TestAggregatedDividendAmountCorrectionAndCurrencySeparation(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	before := totalDividendCash(t, e)
	// Before payment: aggregate 10+5 -> correction 12+8 on the same key.
	future := `{"type":"DIVIDEND","exDate":"2026-12-01","payDate":"2026-12-10","amount":"10","currency":"JPY","source":"test"}`
	ingestCorporateJSON(t, e, "7203.T", future+","+dividendItem("", "5", "JPY"))
	if got := totalDividendCash(t, e).Sub(before); !got.IsZero() {
		t.Fatalf("future aggregate paid early: %s", got)
	}
	ingestCorporateJSON(t, e, "7203.T", dividendItem("", "12", "JPY")+","+dividendItem("", "8", "JPY"))
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(2000)) {
		t.Fatalf("corrected aggregate total=%s want2000", got)
	}
	var rows int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&rows)
	if rows != 1 {
		t.Fatalf("correction created %d aggregate actions", rows)
	}

	// Same local ex-date, different currency: two separate canonical events.
	e2 := newEnv(t, rules.Easy, "1000")
	e2.easyBuy("100000")
	e2.setNow(nextDay(e2.now))
	ingestCorporateJSON(t, e2, "7203.T", dividendItem("", "10", "JPY")+","+dividendItem("", "1", "USD"))
	var currencies int
	_ = e2.store.DB.QueryRow(`SELECT COUNT(DISTINCT currency) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e2.inst.ID).Scan(&currencies)
	if currencies != 2 {
		t.Fatalf("same-day different currencies collapsed: %d", currencies)
	}
}

func TestProviderDividendIDsRemainDistinct(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	before := totalDividendCash(t, e)
	actions := dividendItem(`,"id":"regular-2026"`, "10", "JPY") + "," + dividendItem(`,"id":"special-2026"`, "5", "JPY")
	ingestCorporateJSON(t, e, "7203.T", actions)
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(1500)) {
		t.Fatalf("provider-id dividends total=%s want1500", got)
	}
	var rows int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&rows)
	if rows != 2 {
		t.Fatalf("provider IDs collapsed: %d", rows)
	}
}

func TestLateSplitFullyClosedMarginCreatesCanonicalSuccessor(t *testing.T) {
	for _, tc := range []struct{ name, openSide, closeSide string }{
		{name: "long", openSide: "BUY", closeSide: "SELL"},
		{name: "short", openSide: "SELL", closeSide: "BUY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			ctx := context.Background()
			p := openMargin200(t, e, tc.openSide)
			e.setNow(nextDay(e.now))
			e.quote("500")
			if _, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
				Side: tc.closeSide, Quantity: "200", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET", TIF: "DAY",
				MarginPositionID: p.ID, SettlementCurrency: "JPY"}, nil); err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
				t.Fatalf("full close %v %+v", err, orders)
			}
			if open, _ := e.store.MarginPositions(ctx, e.acc.ID, false); len(open) != 0 {
				t.Fatalf("not fully closed: %+v", open)
			}
			day := e.now.Format("2006-01-02")
			a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-closed-"+tc.name, "SPLIT", day, "", "2", "0"))
			if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
				t.Fatal(err)
			}
			e.reopen()
			open, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
			if len(open) != 1 || open[0].QuantityS != "200" || open[0].EntryPriceS != "500" || open[0].DepositJPYS != "150000" {
				t.Fatalf("canonical successor %+v", open)
			}
			var closedCount int
			var closedQty, closedRealized string
			_ = e.store.DB.QueryRow(`SELECT COUNT(*),COALESCE(MAX(quantity),'0'),COALESCE(MAX(realized_pnl_jpy),'0') FROM margin_positions WHERE account_id=? AND instrument_id=? AND status='CLOSED'`,
				e.acc.ID, e.inst.ID).Scan(&closedCount, &closedQty, &closedRealized)
			if closedCount != 1 || closedQty != "0" || closedRealized != "0" {
				t.Fatalf("closed audit row count=%d qty=%s realized=%s", closedCount, closedQty, closedRealized)
			}
			d, _ := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
			// the close settles one calendar-day financing charge.
			want := "1999984"
			if tc.name == "short" {
				want = "1999994"
			}
			if d.TotalAssetsJPY != want {
				t.Fatalf("net equity after closed-position split=%s want%s", d.TotalAssetsJPY, want)
			}
		})
	}
}

func TestDividendExactDuplicateNoIDRowsPayOnce(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	before := totalDividendCash(t, e)
	row := dividendItem("", "10", "JPY")
	ingestCorporateJSON(t, e, "7203.T", row+","+row)
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("exact duplicate history rows paid %s want1000", got)
	}
	var rows int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM corporate_actions WHERE instrument_id=? AND action_type='DIVIDEND'`, e.inst.ID).Scan(&rows)
	if rows != 1 {
		t.Fatalf("duplicate rows created %d actions", rows)
	}
	// Reversed duplicate ordering and a separate refresh remain idempotent.
	ingestCorporateJSON(t, e, "7203.T", row+","+row)
	if got := totalDividendCash(t, e).Sub(before); !got.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("reversed/refresh duplicate double paid: %s", got)
	}
}

func TestLateSplitMarginAccrualIsPreserved(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	p := openMargin200(t, e, "BUY")
	now := e.now.Add(48 * time.Hour)
	e.setNow(now)
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, now); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	before := ps[0].AccruedInterestJPY
	if !before.IsPositive() {
		t.Fatal("accrual not applied")
	}
	day := now.Format("2006-01-02")
	a, _ := e.store.UpsertCorporateAction(ctx, action("late-split-accrual", "SPLIT", day, "", "2", "0"))
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 || ps[0].QuantityS != "400" || !ps[0].AccruedInterestJPY.Equal(before) {
		t.Fatalf("accrual lost in split fold: %+v", ps)
	}
	_ = p
}

// Cash in a currency the provider did not name, or that this app does not hold,
// must not be paid as if it were the listing's. A split needs no currency.
func TestDividendWithoutAKnownCurrencyIsNotPaid(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	e.easyBuy("100000")
	e.setNow(nextDay(e.now))
	before := totalDividendCash(t, e)
	ingestCorporateJSON(t, e, "7203.T", dividendItem("", "10", "")+","+dividendItem("", "10", "KRW")+
		`,{"type":"SPLIT","exDate":"2026-12-01","ratio":"2","currency":"","source":"test"}`)
	if got := totalDividendCash(t, e).Sub(before); !got.IsZero() {
		t.Errorf("paid %s", got)
	}
	var kinds string
	if err := e.store.DB.QueryRow(`SELECT group_concat(action_type||currency) FROM corporate_actions WHERE instrument_id=?`, e.inst.ID).Scan(&kinds); err != nil || kinds != "SPLITJPY" {
		t.Errorf("stored %q, %v", kinds, err)
	}
}
