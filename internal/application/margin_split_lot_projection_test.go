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

func TestMarginTransferBasisAfterLateSplitClose(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	e.quote("1000")
	if _, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "500"}}}, nil); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, dst.ID, false)
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	audit5Trade(t, e, dst.ID, "SELL", "200", "CLOSE", ps[0].ID)
	audit5Split(t, e, "audit7-transferbasis", e.now.Format("2006-01-02"))
	ps, _ = e.store.MarginPositions(ctx, dst.ID, false)
	for _, p := range ps {
		t.Logf("qty=%s collateral=%s transferredBasis=%s", p.QuantityS, p.DepositJPYS, p.TransferredValueJPYS)
		if p.TransferredValueJPYS != "120000" {
			t.Fatalf("expected remaining transfer basis120000 for800/1000 of original150000, got%s", p.TransferredValueJPYS)
		}
	}
}
func TestProjectionKeepsDistinctLotsAndCollateralFacts(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	e.quote("1000")
	if _, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "500"}}}, nil); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, dst.ID, false)
	e.setNow(e.now.Add(time.Minute))
	e.quote("1000")
	if _, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: dst.ID, ToAccountID: e.acc.ID, Margin: []storage.TransferMargin{{PositionID: ps[0].ID, Quantity: "250"}}}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	if _, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit7-merge1", e.now.Format("2006-01-02"))
	ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	t.Logf("first %+v", ps)
	if len(ps) != 2 || !sumDeposit(ps).Equal(decimal.NewFromInt(325000)) {
		t.Fatalf("first split must keep two distinct lots with total325000 collateral, got%+v", ps)
	}
	e.reopen()
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("250")
	audit5Split(t, e, "audit7-merge2", e.now.Format("2006-01-02"))
	ps, _ = e.store.MarginPositions(ctx, e.acc.ID, false)
	if len(ps) != 2 || !sumDeposit(ps).Equal(decimal.NewFromInt(325000)) {
		t.Fatalf("second split must retain two lots and all325000 collateral facts, got%+v", ps)
	}
}

func sumDeposit(ps []storage.MarginPosition) decimal.Decimal {
	total := decimal.Zero
	for _, p := range ps {
		total = total.Add(decimal.RequireFromString(p.DepositJPYS))
	}
	return total
}
