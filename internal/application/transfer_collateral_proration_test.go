package application

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
)

// Freshly confirmed collateral is part of transferred basis. A partial close
// prorates it, a later full transfer carries the remaining basis, and a restart
// must preserve it.
func TestCollateralBasisProratesCloseTransferRestart(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit13MarginMove(t, e, e.acc.ID, b.ID, "200")
	audit12Deposit(t, e, b.ID)
	var collateral string
	if err := e.store.DB.QueryRow(`SELECT amount_jpy FROM margin_collateral_events WHERE account_id=?`, b.ID).Scan(&collateral); err != nil {
		t.Fatal(err)
	}
	if collateral == "0" || collateral == "" {
		t.Fatalf("expected observed fresh collateral, got %s", collateral)
	}
	applyDiffSplits(t, e, "audit13-collateral-prorate", []string{"2"})
	e.reopen()
	ps, err := e.store.MarginPositions(ctx, b.ID, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions %v %v", ps, err)
	}
	if ps[0].QuantityS != "200" {
		t.Fatalf("post-split quantity %s, want 200", ps[0].QuantityS)
	}
	tv0 := decimal.RequireFromString(ps[0].TransferredValueJPYS)
	dep0 := decimal.RequireFromString(ps[0].DepositJPYS)
	// one day's financing on the original lot is rounded into the
	// transfer price, so the 200-share transfer PNL is 60000 minus the 8 JPY
	// closed/allocated fee, i.e. 59992.
	if !tv0.Sub(dep0).Equal(decimal.NewFromInt(59992)) {
		t.Fatalf("post-split basis-deposit=%s, want transfer PNL59992 after as-of fee (tv%s dep%s)",
			tv0.Sub(dep0), ps[0].TransferredValueJPYS, ps[0].DepositJPYS)
	}
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", ps[0].ID)
	ps, err = e.store.MarginPositions(ctx, b.ID, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions after close %v %v", ps, err)
	}
	wantTV, wantDep := tv0.Div(decimal.NewFromInt(2)), dep0.Div(decimal.NewFromInt(2))
	gotTV, gotDep := decimal.RequireFromString(ps[0].TransferredValueJPYS), decimal.RequireFromString(ps[0].DepositJPYS)
	// Close prorates transferred basis with 4-decimal rounding; accept the
	// sub-yen residual while still requiring proportional collateral/basis.
	if ps[0].QuantityS != "100" || gotDep.Sub(wantDep).Abs().GreaterThan(decimal.RequireFromString("0.01")) ||
		gotTV.Sub(wantTV).Abs().GreaterThan(decimal.RequireFromString("0.01")) {
		t.Fatalf("partial close position qty%s dep%s tv%s, want 100/~%s/~%s",
			ps[0].QuantityS, ps[0].DepositJPYS, ps[0].TransferredValueJPYS, wantDep, wantTV)
	}
	e.reopen()
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	remaining := ps[0].ID
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{
		FromAccountID: b.ID, ToAccountID: e.acc.ID,
		Margin: []storage.TransferMargin{{PositionID: remaining, Quantity: "100"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	apos, err := e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	// A full transfer resets the moved lot's transferred basis to its current
	// canonical equity. At unchanged800 that is the prior proportional basis
	// less the as-of fee, rounded to yen: 51004.
	wantReturnTV := decimal.NewFromInt(51004)
	for _, mp := range apos {
		if mp.QuantityS == "100" && mp.TransferCount > 0 {
			if decimal.RequireFromString(mp.DepositJPYS).Sub(wantDep).Abs().LessThanOrEqual(decimal.RequireFromString("0.01")) &&
				decimal.RequireFromString(mp.TransferredValueJPYS).Equal(wantReturnTV) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("returned 100-share position not found in source account")
	}
	e.reopen()
	apos, err = e.store.MarginPositions(ctx, e.acc.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, mp := range apos {
		if mp.QuantityS == "100" && mp.TransferCount > 0 &&
			(decimal.RequireFromString(mp.DepositJPYS).Sub(wantDep).Abs().GreaterThan(decimal.RequireFromString("0.01")) ||
				!decimal.RequireFromString(mp.TransferredValueJPYS).Equal(wantReturnTV)) {
			t.Fatalf("restart changed returned basis dep%s tv%s, want ~%s/%s", mp.DepositJPYS, mp.TransferredValueJPYS, wantDep, wantReturnTV)
		}
	}
}
