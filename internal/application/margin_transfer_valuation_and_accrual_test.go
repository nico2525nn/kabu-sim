package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestPostEventMarginTransferBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	if _, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit8-after-event-transfer", e.now.Format("2006-01-02"))
	ps, _ := e.store.MarginPositions(ctx, dst.ID, false)
	d, err := e.svc.AccountDetail(ctx, e.user.ID, dst.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("positions=%+v total=%s funding=%s investment=%s views=%+v", ps, d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, d.MarginPositions)
	if len(ps) != 1 || ps[0].TransferredValueJPYS != "44996" {
		t.Fatalf("basis45000 minus one-day fee3.8356 rounded to yen must be44996; got%+v", ps)
	}
}

func TestSuccessorDoesNotAccrueSameDayTwice(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "400", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now); err != nil {
		t.Fatal(err)
	}
	audit5Trade(t, e, e.acc.ID, "SELL", "400", "CLOSE", pid)
	audit5Split(t, e, "audit8-successor-accrual", e.now.Format("2006-01-02"))
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 1 {
		t.Fatalf("expected successor, %+v", ps)
	}
	before := ps[0].AccruedInterestJPY
	if err := e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now); err != nil {
		t.Fatal(err)
	}
	ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if !ps[0].AccruedInterestJPY.Equal(before) {
		t.Fatalf("same-date accrual must be idempotent after split successor: before%s after%s", before, ps[0].AccruedInterestJPY)
	}
}

func TestPartialTransferDoesNotAccrueSameDayTwice(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("1000")
	if err = e.store.AccrueMarginPositions(ctx, e.acc.ID, e.now); err != nil {
		t.Fatal(err)
	}
	if _, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, dst.ID, false)
	before := ps[0].AccruedInterestJPY
	if err = e.store.AccrueMarginPositions(ctx, dst.ID, e.now); err != nil {
		t.Fatal(err)
	}
	ps, _ = e.store.MarginPositions(ctx, dst.ID, false)
	if !ps[0].AccruedInterestJPY.Equal(before) {
		t.Fatalf("same-date transferred accrual must be idempotent: before%s after%s", before, ps[0].AccruedInterestJPY)
	}
}
