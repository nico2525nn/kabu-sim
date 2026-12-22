package application

import (
	"context"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
)

// Close and transfer estimates must include the same unbooked calendar-day
// financing that execution books inside the command transaction.
func TestEstimateAsOfMatchesExecution(t *testing.T) {
	for _, qty := range []string{"1000", "100"} {
		t.Run("close_"+qty, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			ctx := context.Background()
			pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(23 * time.Hour))
			e.quote("1000")
			est, err := e.svc.EstimateOrder(ctx, e.user.ID, OrderInput{
				AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: qty,
				Product: "MARGIN", Effect: "CLOSE", MarginPositionID: pid, Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _, fills, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
				AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: qty,
				Product: "MARGIN", Effect: "CLOSE", MarginPositionID: pid, Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(fills) != 1 || est.TotalJPY != fills[0].SettledAmountJPYS {
				t.Fatalf("close estimate %s != executed %v (qty%s)", est.TotalJPY, fills, qty)
			}
		})
	}

	t.Run("transfer_preview", func(t *testing.T) {
		e := newEnv(t, rules.Full, "1000")
		ctx := context.Background()
		b := audit10B(t, e)
		pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
		e.setNow(e.now.Add(23 * time.Hour))
		e.quote("1000")
		in := storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID,
			Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "1000"}}}
		preview, err := e.svc.PreviewTransfer(ctx, e.user.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		result, err := e.svc.Transfer(ctx, e.user.ID, in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if preview.ValueJPY != result.ValueJPY {
			t.Fatalf("transfer preview %s != executed %s", preview.ValueJPY, result.ValueJPY)
		}
		if preview.ValueJPY != "299923" {
			t.Fatalf("transfer preview must be net of one day fee: got %s want299923", preview.ValueJPY)
		}
	})
}
