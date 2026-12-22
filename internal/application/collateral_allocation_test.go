package application

import (
	"context"
	"github.com/shopspring/decimal"
	"testing"

	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestSmallDepositNeverRemovesOtherLotCollateral(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	for range 4 {
		audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	}
	e.quote("800")
	if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("2", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	rows, err := e.store.DB.Query(`SELECT amount_jpy FROM margin_collateral_events WHERE account_id=?`, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var amount string
		if err := rows.Scan(&amount); err != nil {
			t.Fatal(err)
		}
		if !decimal.RequireFromString(amount).IsPositive() {
			t.Errorf("deposit must only add collateral to every lot, got allocation %s", amount)
		}
		total = total.Add(decimal.RequireFromString(amount))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !total.Equal(decimal.NewFromInt(2)) {
		t.Fatalf("allocations must preserve the two-yen budget, got %s", total)
	}
}
