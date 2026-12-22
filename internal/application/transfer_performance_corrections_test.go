package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestTransferRestatementDoesNotRepeatOnNextSplit(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Margin: []storage.TransferMargin{{PositionID: p, Quantity: "100"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit9-flow-first", e.now.Format("2006-01-02"))
	d1, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first: total=%s funding=%s pnl=%s return=%v", d1.TotalAssetsJPY, d1.FundingJPY, d1.InvestmentPNLJPY, d1.ReturnPercent)
	e.reopen()
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("400")
	audit5Split(t, e, "audit9-flow-second", e.now.Format("2006-01-02"))
	d2, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("second: total=%s funding=%s pnl=%s return=%v", d2.TotalAssetsJPY, d2.FundingJPY, d2.InvestmentPNLJPY, d2.ReturnPercent)
	if d2.FundingJPY != "1044996" || d2.InvestmentPNLJPY != "0" {
		t.Fatalf("second split must not repeat prior transfer correction: expected funding1044996/pnl0, actual funding%s/pnl%s", d2.FundingJPY, d2.InvestmentPNLJPY)
	}
}

func TestTransferRestatementCorrectsReturn(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Margin: []storage.TransferMargin{{PositionID: p, Quantity: "100"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit9-return", e.now.Format("2006-01-02"))
	d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.ReturnPercent == nil {
		t.Fatal("expected valid return")
	}
	t.Logf("total%s funding%s pnl%s return%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, *d.ReturnPercent)
	if *d.ReturnPercent != "0.00" {
		t.Fatalf("untraded recipient must have zero return after transfer correction, actual%s", *d.ReturnPercent)
	}
}
