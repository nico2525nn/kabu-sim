package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func appCode(err error) string {
	var app *storage.AppError
	if errors.As(err, &app) {
		return app.Code
	}
	return ""
}

// A damaged row used to be read as zero, so the account looked empty and could
// be traded on.
func TestDamagedStoredValuesAreErrorsNotZero(t *testing.T) {
	for name, damage := range map[string]string{
		"cash":        `UPDATE cash_balances SET amount='12x4'`,
		"holding":     `UPDATE holdings SET quantity='1OO'`,
		"margin":      `UPDATE margin_positions SET deposit_jpy='?'`,
		"performance": `UPDATE account_performance SET base_equity_jpy='nan?'`,
		"time":        `UPDATE margin_positions SET opened_at='yesterday'`,
		"fx":          `UPDATE quotes SET price='-' WHERE instrument_id='FX:USDJPY'`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, rules.Full, "1000")
			e.fullBuy("100", "MARKET", "", "", "")
			e.marginBuy("100", "", "")
			if err := e.store.SetFX(ctx, money.Must("150", money.JPY).Amount, e.now.Format(time.RFC3339), "test"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := e.store.DB.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if d, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID); !errors.Is(err, storage.ErrCorrupt) {
				t.Errorf("detail = %s, %v; want ErrCorrupt", d.TotalAssetsJPY, err)
			}
			if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000", money.JPY), nil); !errors.Is(err, storage.ErrCorrupt) {
				t.Errorf("deposit error = %v; want ErrCorrupt", err)
			}
		})
	}
}

// "95o" as a stop-loss used to mean "no stop-loss".
func TestUnreadableOrderNumbersRefuseTheOrder(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	base := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Type: "MARKET", Quantity: "100"}
	for name, set := range map[string]func(*OrderInput){
		"stop loss":      func(in *OrderInput) { in.StopLossPrice = "95o" },
		"take profit":    func(in *OrderInput) { in.TakeProfitPrice = "1,200" },
		"negative stop":  func(in *OrderInput) { in.StopLossPrice = "-950" },
		"quantity":       func(in *OrderInput) { in.Quantity = "1e999999999" },
		"expected price": func(in *OrderInput) { in.ExpectedPrice = "x" },
	} {
		in := base
		set(&in)
		if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, in, nil); appCode(err) != "VALIDATION" {
			t.Errorf("%s: error = %v; want VALIDATION", name, err)
		}
	}
	orders, err := e.store.ListOrders(ctx, e.acc.ID, nil, 10)
	if err != nil || len(orders) != 0 {
		t.Fatalf("orders = %d, %v; want none", len(orders), err)
	}
}

// Without a rate, dollars were counted as yen and the return chain, the
// negative-equity record and the flow facts were written from that number.
func TestDepositWithoutFXLeavesTheReturnChainAlone(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	if err := e.store.SetFX(ctx, money.Must("150", money.JPY).Amount, e.now.Format(time.RFC3339), "test"); err != nil {
		t.Fatal(err)
	}
	acc, err := e.svc.CreateAccount(ctx, e.user.ID, "usd", rules.Full, money.Must("10000", money.USD), nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := e.store.Equity(ctx, acc.ID)
	if err != nil || !before.Known || before.JPY.String() != "1500000" {
		t.Fatalf("equity = %+v, %v", before, err)
	}
	if _, err := e.store.DB.Exec(`DELETE FROM quotes WHERE instrument_id='FX:USDJPY'`); err != nil {
		t.Fatal(err)
	}
	if eq, err := e.store.Equity(ctx, acc.ID); err != nil || eq.Known {
		t.Fatalf("equity = %+v, %v; must be marked unknown", eq, err)
	}
	if _, err := e.svc.Deposit(ctx, e.user.ID, acc.ID, money.Must("300000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetFX(ctx, money.Must("150", money.JPY).Amount, e.now.Format(time.RFC3339), "test"); err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.AccountDetail(ctx, e.user.ID, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "1800000" || d.ReturnPercent == nil || *d.ReturnPercent != "0.00" {
		t.Fatalf("assets %s return %v; want 1800000 and 0.00", d.TotalAssetsJPY, d.ReturnPercent)
	}
}
