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

// The user confirms the estimate, so the close must pay exactly that.
func TestMarginCloseEstimateIsWhatTheFillPays(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	if err := e.marginBuy("300", "", ""); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(3 * 24 * time.Hour))
	e.quote("1037")
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: "100", Product: "MARGIN", Effect: "CLOSE", Type: "MARKET"}
	view, err := e.svc.EstimateOrder(ctx, e.user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	_, _, fills, err := e.svc.PlaceFull(ctx, e.user.ID, in, nil)
	if err != nil || len(fills) != 1 {
		t.Fatalf("fills = %+v, %v", fills, err)
	}
	if got := fills[0].SettledAmountJPY.String(); got != view.TotalJPY {
		t.Errorf("fill paid %s, estimate said %s", got, view.TotalJPY)
	}
}

func TestEasyOrdersRefuseMargin(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Easy, "1000")
	for _, effect := range []string{"OPEN", "CLOSE"} {
		_, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Product: "MARGIN", Effect: effect}, nil)
		if appCode(err) != "MODE_BLOCKED" {
			t.Errorf("easy margin %s = %v; want MODE_BLOCKED", effect, err)
		}
	}
}

func TestTransferredMarginOrderSaysSo(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	if err := e.marginBuy("100", "1200", "900"); err != nil {
		t.Fatal(err)
	}
	positions, err := e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil || len(positions) != 1 {
		t.Fatal(positions, err)
	}
	to, err := e.svc.CreateAccount(ctx, e.user.ID, "to", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: to.ID,
		Margin: []storage.TransferMargin{{PositionID: positions[0].ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	var moved, told int
	if err := e.store.DB.QueryRow(`SELECT COUNT(*),COUNT((SELECT 1 FROM order_events v WHERE v.order_id=o.id AND v.kind='TRANSFERRED')) FROM orders o
		WHERE o.account_id=? AND o.status IN ('PENDING','ACTIVE')`, to.ID).Scan(&moved, &told); err != nil {
		t.Fatal(err)
	}
	if moved != 2 || told != 2 {
		t.Errorf("moved %d exits, %d of them recorded it; want 2 and 2", moved, told)
	}
}

// Leaving a split out would misstate every holding of the instrument, but it
// must not stop the actions of other instruments.
func TestUnreadableSplitIsAnErrorAndStopsOnlyItself(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("100", "MARKET", "", "", "")
	add := func(id, instrument, date string) {
		if _, err := e.store.DB.Exec(`INSERT INTO corporate_actions(id,action_key,instrument_id,action_type,ex_date,ratio,cash_amount,currency,status,source,provider_version,payload_json,discovered_at)
			VALUES(?,?,?,'SPLIT',?,'2','0','JPY','VERIFIED','test','v','{}',?)`, id, id, instrument, date, e.now.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	other := e.inst
	other.ID, other.LocalSymbol, other.ProviderSymbol = "JP:9999", "9999", "9999.T"
	if _, err := e.store.UpsertInstrument(ctx, other); err != nil {
		t.Fatal(err)
	}
	add("bad", e.inst.ID, "2026-13-45")
	add("good", other.ID, e.now.AddDate(0, 0, -3).Format(time.DateOnly))
	pending, err := e.store.PendingCorporateActions(ctx)
	if err != nil || len(pending) != 1 || pending[0].ID != "good" {
		t.Errorf("pending = %+v, %v; want only the readable one", pending, err)
	}
	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000", money.JPY), nil); !errors.Is(err, storage.ErrCorrupt) {
		t.Errorf("deposit = %v; want ErrCorrupt", err)
	}
}

func TestStorageFailureIsNotReportedAsNotFound(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	if _, err := e.store.DB.Exec(`UPDATE accounts SET created_at='yesterday'`); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"orders": func() error { _, _, err := e.svc.Orders(ctx, e.user.ID, e.acc.ID, nil, 10, ""); return err },
		"deposit": func() error {
			_, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1", money.JPY), nil)
			return err
		},
		"estimate": func() error { _, err := e.svc.EstimateSellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID); return err },
		"note":     func() error { _, err := e.svc.AddJournal(ctx, e.user.ID, e.acc.ID, "", "", "x"); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, storage.ErrCorrupt) {
			t.Errorf("%s = %v; want ErrCorrupt", name, err)
		}
	}
}
