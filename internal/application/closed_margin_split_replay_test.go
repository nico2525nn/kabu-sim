package application

import (
	"context"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit5Trade(t *testing.T, e *testEnv, account, side, qty, effect, pid string) string {
	t.Helper()
	_, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: account, InstrumentID: e.inst.ID, Side: side, Quantity: qty, Product: "MARGIN", Effect: effect, MarginPositionID: pid, Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if effect == "OPEN" {
		ps, _ := e.store.MarginPositions(context.Background(), account, false)
		return ps[len(ps)-1].ID
	}
	return pid
}
func audit5Split(t *testing.T, e *testEnv, key, date string) {
	t.Helper()
	a, err := e.store.UpsertCorporateAction(context.Background(), action(key, "SPLIT", date, "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
}
func audit5State(t *testing.T, e *testEnv, account string) (decimal.Decimal, string) {
	t.Helper()
	ps, err := e.store.MarginPositions(context.Background(), account, false)
	if err != nil {
		t.Fatal(err)
	}
	q := decimal.Zero
	for _, p := range ps {
		q = q.Add(p.Quantity)
		t.Logf("position id=%s qty=%s entry=%s deposit=%s realized=%s", p.ID, p.QuantityS, p.EntryPriceS, p.DepositJPYS, p.RealizedPNLJPYS)
	}
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, account)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("assets=%s", d.TotalAssetsJPY)
	return q, d.TotalAssetsJPY
}
func TestClosedPreEventReduction(t *testing.T) {
	for _, side := range []string{"BUY", "SELL"} {
		t.Run(side, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			opposite := "SELL"
			if side == "SELL" {
				opposite = "BUY"
			}
			pid := audit5Trade(t, e, e.acc.ID, side, "400", "OPEN", "")
			e.setNow(e.now.Add(time.Minute))
			e.quote("1000")
			audit5Trade(t, e, e.acc.ID, opposite, "100", "CLOSE", pid)
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("500")
			day := e.now.Format("2006-01-02")
			audit5Trade(t, e, e.acc.ID, opposite, "300", "CLOSE", pid)
			audit5Split(t, e, "audit5-preclose", day)
			e.reopen()
			q, assets := audit5State(t, e, e.acc.ID)
			// the close settles the one-day financing charge.
			wantAssets := "1999976"
			if side == "SELL" {
				wantAssets = "1999990"
			}
			if q.String() != "300" || assets != wantAssets {
				t.Fatalf("expected remaining300 and fee-adjusted assets%s; got %s/%s", wantAssets, q, assets)
			}
		})
	}
}
func TestOpeningIdentityAcrossAccounts(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("2000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	aID := audit5Trade(t, e, e.acc.ID, "BUY", "400", "OPEN", "")
	bID := audit5Trade(t, e, b.ID, "BUY", "800", "OPEN", "")
	// Stabilize the origin chosen by the suspect ORDER BY fill.id lookup.
	_, err = e.store.DB.Exec(`UPDATE fills SET id=CASE WHEN account_id=? THEN '000-a-origin' ELSE '999-b-origin' END WHERE effect='OPEN'`, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	day := e.now.Format("2006-01-02")
	audit5Trade(t, e, e.acc.ID, "SELL", "400", "CLOSE", aID)
	audit5Trade(t, e, b.ID, "SELL", "800", "CLOSE", bID)
	audit5Split(t, e, "audit5-identity", day)
	e.reopen()
	qa, aa := audit5State(t, e, e.acc.ID)
	qb, ab := audit5State(t, e, b.ID)
	if qa.String() != "400" || qb.String() != "800" || aa != "1999970" || ab != "1999938" {
		t.Fatalf("As-of financing: expected A400/1999970 B800/1999938; got A%s/%s B%s/%s", qa, aa, qb, ab)
	}
}
func TestMultipleSplitsClosedLineage(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "400", "OPEN", "")
	day1 := e.now.Add(24 * time.Hour).Format("2006-01-02")
	e.setNow(e.now.Add(48 * time.Hour))
	e.quote("250")
	day2 := e.now.Format("2006-01-02")
	audit5Trade(t, e, e.acc.ID, "SELL", "400", "CLOSE", pid)
	audit5Split(t, e, "audit5-split1", day1)
	e.reopen()
	audit5Split(t, e, "audit5-split2", day2)
	e.reopen()
	q, assets := audit5State(t, e, e.acc.ID)
	ps, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	var dep, realized string
	if err := e.store.DB.QueryRow(`SELECT SUM(CAST(deposit_jpy AS REAL)),SUM(CAST(realized_pnl_jpy AS REAL)) FROM margin_positions WHERE account_id=?`, e.acc.ID).Scan(&dep, &realized); err != nil {
		t.Fatal(err)
	}
	t.Logf("all-lineage deposit=%s realized=%s; expected225000/0", dep, realized)
	for _, p := range ps {
		if p.EntryPriceS != "250" {
			t.Errorf("every surviving share has split-adjusted entry250, got %s", p.EntryPriceS)
		}
	}
	if q.String() != "1200" || assets != "1999939" {
		t.Fatalf("As-of financing: expected1200/1999939 got%s/%s", q, assets)
	}
}

var _ storage.Account
