package application

import (
	"context"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestReturnedLotSinceTransfer(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "early", false: "late"}[early], func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if early {
				applyDiffSplits(t, e, "audit14-return", []string{"2"})
			}
			audit13MarginMove(t, e, e.acc.ID, b.ID, "200")
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			audit13MarginMove(t, e, b.ID, e.acc.ID, "100")
			if !early {
				applyDiffSplits(t, e, "audit14-return", []string{"2"})
			}
			e.reopen()
			d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s", diffSnapshot(t, e, e.acc.ID))
			for _, p := range d.MarginPositions {
				since := "nil"
				if p.SinceTransferPNLJPY != nil {
					since = *p.SinceTransferPNLJPY
				}
				t.Logf("qty=%s dep=%s tv=%s eq=%s since=%s", p.QuantityS, p.DepositJPYS, p.TransferredValueJPYS, p.EquityJPY, since)
				if p.SinceTransferPNLJPY != nil && *p.SinceTransferPNLJPY != "0" {
					t.Errorf("all returned shares priced constantly800 must since-transfer PNL0; got%s", *p.SinceTransferPNLJPY)
				}
			}
		})
	}
}

func TestCollateralBelongsToClosedLot(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit13MarginMove(t, e, e.acc.ID, b.ID, "100")
	first := audit13MarginPID(t, e, b.ID)
	audit12Deposit(t, e, b.ID)
	var observed string
	if err := e.store.DB.QueryRow(`SELECT amount_jpy FROM margin_collateral_events WHERE account_id=?`, b.ID).Scan(&observed); err != nil {
		t.Fatal(err)
	}
	// As-of fees reduce pre-transfer equity slightly, so normal
	// top-up allocates 6007.6712328767123288 rather than the old no-fee 6000.
	if observed != "6007.6712328767123288" {
		t.Fatalf("expected observed as-of collateral6007.6712328767123288, actual%s", observed)
	}
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit13MarginMove(t, e, e.acc.ID, b.ID, "100")
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", first)
	applyDiffSplits(t, e, "audit14-close-lot", []string{"2"})
	e.reopen()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", diffSnapshot(t, e, b.ID))
	if len(d.MarginPositions) != 1 {
		t.Fatalf("want one remaining lot, got%d", len(d.MarginPositions))
	}
	p := d.MarginPositions[0]
	if p.DepositJPYS != "15000" {
		t.Errorf("first lot owns the fresh collateral and is fully closed, untouched second lot deposit must15000; actual%s", p.DepositJPYS)
	}
	if p.TransferredValueJPYS != "44996" {
		t.Errorf("second lot canonical basis45000 minus one-day fee3.8356 rounded to yen =44996, actual%s", p.TransferredValueJPYS)
	}
	var cash string
	if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, b.ID).Scan(&cash); err != nil {
		t.Fatal(err)
	}
	if cash != "1144996.3287671232876712" {
		t.Errorf("B cash initial1000000+deposit100000-observed collateral6007.671... + first-close51003.835... - rounding =1144996.3287..., actual%s", cash)
	}
}
