package application

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestTransferPreviewRejectsCashBeyondAvailable(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	dest, err := e.svc.CreateAccount(ctx, e.user.ID, "移行先", rules.Easy, money.Money{Currency: money.JPY, Amount: decimal.Zero}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.PreviewTransfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dest.ID,
		Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "999999999999"}}})
	if err != nil || p.CanSubmit {
		t.Fatalf("preview can submit=%t err=%v warnings=%v", p.CanSubmit, err, p.Warnings)
	}
}

func TestTransferPreviewSumsCashRowsPerCurrency(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	dest, err := e.svc.CreateAccount(ctx, e.user.ID, "移行先", rules.Easy, money.Money{Currency: money.JPY, Amount: decimal.Zero}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.PreviewTransfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dest.ID,
		Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "1200000"}, {Currency: money.JPY, Amount: "1200000"}}})
	if err != nil || p.CanSubmit {
		t.Fatalf("two 1.2M rows against 2M should not submit: can=%t err=%v", p.CanSubmit, err)
	}
}
