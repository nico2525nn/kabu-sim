package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit10B(t *testing.T, e *testEnv) storage.Account {
	t.Helper()
	b, err := e.svc.CreateAccount(context.Background(), e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func audit10Move(t *testing.T, e *testEnv, b storage.Account, pids ...string) {
	t.Helper()
	ms := []storage.TransferMargin{}
	for _, p := range pids {
		ms = append(ms, storage.TransferMargin{PositionID: p, Quantity: "100"})
	}
	_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Margin: ms}, nil)
	if err != nil {
		t.Fatal(err)
	}
}
func TestSourceTWRUsesCanonicalTransferBoundary(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p)
	audit5Split(t, e, "audit10-source", e.now.Format("2006-01-02"))
	e.reopen()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// At the only flow boundary, 2,000 split shares have P&L 600,000.
	// Canonical source before=2,600,000 and after=2,555,000; no subsequent return.
	got := "nil"
	if d.ReturnPercent != nil {
		got = *d.ReturnPercent
	}
	t.Logf("total=%s funding=%s pnl=%s return=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, got)
	if got != "30.00" {
		t.Errorf("canonical TWR want30.00 actual%s", got)
	}
}
func TestNonpositiveTransferBasisStillNeedsRestatement(t *testing.T) {
	for _, price := range []string{"600", "700"} {
		t.Run(price, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote(price)
			audit10Move(t, e, b, p)
			audit5Split(t, e, "audit10-nonpositive", e.now.Format("2006-01-02"))
			e.reopen()
			d, err := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			got := "nil"
			if d.ReturnPercent != nil {
				got = *d.ReturnPercent
			}
			t.Logf("total=%s funding=%s pnl=%s return=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, got)
			if d.FundingJPY != d.TotalAssetsJPY || d.InvestmentPNLJPY != "0" || got != "0.00" {
				t.Errorf("untraded recipient must funding=total,pnl0,return0; actual total=%s funding=%s pnl=%s return=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, got)
			}
		})
	}
}
func TestTwoOriginsInOneTransfer(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	p1 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	p2 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p1, p2)
	a, err := e.store.UpsertCorporateAction(context.Background(), action("audit10-two-origins", "SPLIT", e.now.Format("2006-01-02"), "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.store.ApplyCorporateAction(context.Background(), a.ID)
	if err != nil {
		t.Errorf("two independent transferred lots must split atomically; actual error %v", err)
	}
	d, derr := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
	if derr != nil {
		t.Fatal(derr)
	}
	t.Logf("after apply total=%s funding=%s pnl=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
	if d.TotalAssetsJPY != "1089992" || d.FundingJPY != "1089992" {
		t.Errorf("canonical recipient want1089992 total/funding; actual%s/%s", d.TotalAssetsJPY, d.FundingJPY)
	}
}
func TestZeroRemainingCanonicalDeltaReversesPriorCorrection(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	day1 := e.now.Add(24 * time.Hour).Format("2006-01-02")
	e.setNow(e.now.Add(48 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p)
	audit5Split(t, e, "audit10-forward", day1)
	e.reopen()
	a, err := e.store.UpsertCorporateAction(context.Background(), action("audit10-reverse", "SPLIT", e.now.Format("2006-01-02"), "", "0.5", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := "nil"
	if d.ReturnPercent != nil {
		got = *d.ReturnPercent
	}
	t.Logf("total=%s funding=%s pnl=%s return=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, got)
	if d.TotalAssetsJPY != "1009985" || d.FundingJPY != "1009985" || d.InvestmentPNLJPY != "0" || got != "0.00" {
		t.Errorf("net-one split must reverse historical adjustment: actual total=%s funding=%s pnl=%s return=%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, got)
	}
}
