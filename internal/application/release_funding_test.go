package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestFundingInUSDWaitsForAnObservedRate(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	usd := money.Money{Currency: money.USD, Amount: decimal.NewFromInt(100)}
	from, err := e.store.CreateAccount(ctx, e.user.ID, "USD", rules.Easy, usd, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := storage.TransferInput{
		UserID: e.user.ID, FromAccountID: from.ID, ToAccountID: e.acc.ID,
		Cash: []storage.TransferCash{{Currency: money.USD, Amount: "100"}},
	}
	if _, err := e.store.DB.ExecContext(ctx, "DELETE FROM quotes WHERE instrument_id='FX:USDJPY'"); err != nil {
		t.Fatal(err)
	}
	assertUnavailable := func(err error) {
		t.Helper()
		var failure *storage.AppError
		if !errors.As(err, &failure) || failure.Code != "FX_UNAVAILABLE" {
			t.Fatalf("expected FX_UNAVAILABLE, got %v", err)
		}
	}
	_, err = e.store.CreateAccount(ctx, e.user.ID, "Unavailable", rules.Easy, usd, nil)
	assertUnavailable(err)
	_, _, err = e.store.DepositReceipt(ctx, e.user.ID, from.ID, usd, nil)
	assertUnavailable(err)
	_, err = e.svc.PreviewTransfer(ctx, e.user.ID, transfer)
	assertUnavailable(err)
	_, err = e.store.Transfer(ctx, transfer, nil)
	assertUnavailable(err)
	if err := e.store.SetFX(ctx, decimal.NewFromInt(150), e.now.Format(time.RFC3339), "test"); err != nil {
		t.Fatal(err)
	}
	result, err := e.store.Transfer(ctx, transfer, nil)
	if err != nil || result.ValueJPY != "15000" {
		t.Fatalf("USD cash must move once at the observed rate: %+v, %v", result, err)
	}
	var count int
	if err := e.store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM accounts WHERE user_id=?", e.user.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("failed USD account creation must roll back: accounts=%d, err=%v", count, err)
	}
	var usdRemaining string
	if err := e.store.DB.QueryRowContext(ctx, "SELECT amount FROM cash_balances WHERE account_id=? AND currency='USD'", from.ID).Scan(&usdRemaining); err != nil || usdRemaining != "0" {
		t.Fatalf("failed USD deposit/transfer must leave no cash changes: balance=%s, err=%v", usdRemaining, err)
	}
}
