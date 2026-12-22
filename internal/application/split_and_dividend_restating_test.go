package application

import (
	"context"
	"kabu-sim/internal/adapters/marketprovider"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestLateSplitAfterMarginPartialClose(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "200", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	id := ps[0].ID
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	ex := e.now.In(time.FixedZone("JST", 9*3600)).Format("2006-01-02")
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "CLOSE", MarginPositionID: id, Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.store.UpsertCorporateAction(ctx, action("audit4-margin-split", "SPLIT", ex, "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	d, _ := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
	t.Logf("after late split remaining=%s entry=%s deposit=%s total=%s", ps[0].QuantityS, ps[0].EntryPriceS, ps[0].DepositJPYS, d.TotalAssetsJPY)
	// the close settles one calendar-day financing charge inside its
	// Tx (200000*.028/365=15.34246575; closed half rounds to an 8 JPY cash
	// reduction and 7.671... remains accrued), so wealth is 1,999,984 not 2m.
	if ps[0].QuantityS != "300" || d.TotalAssetsJPY != "1999984" {
		t.Fatalf("split then close100 should leave300 and fee-adjusted wealth1999984; got %s shares / %s total", ps[0].QuantityS, d.TotalAssetsJPY)
	}
}

func TestLateSplitPreservesTransferredSinceBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("400", "MARKET", "", "", "")
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "200"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	ex := e.now.In(time.FixedZone("JST", 9*3600)).Format("2006-01-02")
	_, _, _, err = e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: dst.ID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.store.UpsertCorporateAction(ctx, action("audit4-transfer-split", "SPLIT", ex, "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	d, _ := e.svc.AccountDetail(ctx, e.user.ID, dst.ID)
	t.Logf("B remaining %+v", d.Holdings)
	if d.Holdings[0].SinceTransferPNLJPY != nil {
		t.Logf("since-transfer PNL=%s", *d.Holdings[0].SinceTransferPNLJPY)
	}
	if len(d.Holdings) != 1 || d.Holdings[0].SinceTransferPNLJPY == nil || *d.Holdings[0].SinceTransferPNLJPY != "0" {
		t.Fatalf("same-price split plus halfsale should keep since-transfer gain0")
	}
}

func TestCalendarPayDateMustJoinHistoricalDividend(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	e.setNow(e.now.Add(24 * time.Hour))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"symbol":"7203.T","actions":[{"type":"DIVIDEND","exDate":"2026-12-01","amount":"10","payDate":null,"currency":"JPY","source":"test"},{"type":"DIVIDEND","exDate":"2026-12-01","amount":null,"payDate":"2026-12-01","currency":"JPY","source":"test"}],"provider":"test","errors":[]}`))
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	if err := e.svc.RefreshCorporateActions(ctx); err != nil {
		t.Fatal(err)
	}
	var pay string
	_ = e.store.DB.QueryRow(`SELECT COALESCE(pay_date,'') FROM corporate_actions WHERE action_type='DIVIDEND'`).Scan(&pay)
	got := totalDividendCash(t, e)
	t.Logf("cash=%s stored paydate=%q", got, pay)
	if got.String() != "1000" {
		t.Fatalf("history amount10 + verified calendar paydate should pay1000, got%s", got)
	}
}
