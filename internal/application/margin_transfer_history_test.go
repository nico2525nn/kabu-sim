package application

import (
	"context"
	"fmt"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

// Production source is unchanged. Copy this file into internal/application and run:
// go test ./internal/application -run TestAudit13 -v -count=1
//
// Root 1 [P1]: storage/accounts.go:446-449 retains only origins CURRENTLY owned
// by an account. A full margin transfer changes account_id (transfers.go:296),
// erasing the source account's zero-margin fact at its later deposit boundary.
// corporate_replay.go:1015-1018 likewise enumerates only current owners, so that
// account's later boundary is skipped. Normal sequence: buy1000@1000 in A;
// next day800, move200 A->B, close100 B, return100 B->A, deposit100000 B;
// discover effective-day 2:1 split, restart. Correct B cash/total/funding1145000,
// PNL0, TWR0.00 (its entry and all post-transfer actions use800, no fees).
// Actual total/funding1145000 and PNL0, but TWR-0.30. Immediate split control0.00.
// No legacy rows, artificial missing facts, database mutations or added A
// collateral are involved; the normal whole-position transfer loses history.
//
// Root 2 [P2]: corporate_replay.go:1157-1158 COLLATERAL changes deposits only,
// omitting topUpMargin's jobs.go:225-229 transferred-value increment. Normal
// move100 A->B at800, deposit100000 B adds observed6000 collateral, late2:1
// split. Correct canonical B transfer basis45000 + fresh collateral6000=51000;
// equity51000 => since-transfer PNL0. Actual basis45000 => false PNL+6000.
// Additional collateral6000 is an immutable, intentionally preserved fact;
// no invalid early-vs-late allocation comparison is used.
// Fixed synthetic quotes/FX and clock, normal application operations only.
func audit13MarginPID(t *testing.T, e *testEnv, acct string) string {
	t.Helper()
	ps, err := e.store.MarginPositions(context.Background(), acct, false)
	if err != nil || len(ps) == 0 {
		t.Fatalf("positions %v %v", ps, err)
	}
	return ps[0].ID
}
func audit13MarginMove(t *testing.T, e *testEnv, from, to, qty string) {
	t.Helper()
	pid := audit13MarginPID(t, e, from)
	_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: from, ToAccountID: to, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: qty}}})
	if err != nil {
		t.Fatal(err)
	}
}
func TestFullMarginReturnThenDeposit(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("early_%v", early), func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if early {
				applyDiffSplits(t, e, "audit13-history", []string{"2"})
			}
			audit13MarginMove(t, e, e.acc.ID, b.ID, "200")
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", audit13MarginPID(t, e, b.ID))
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			audit13MarginMove(t, e, b.ID, e.acc.ID, "100")
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			audit12Deposit(t, e, b.ID)
			var facts int
			if err := e.store.DB.QueryRow(`SELECT count(*) FROM performance_flow_margin_facts f JOIN performance_flow_events e ON e.id=f.event_id WHERE e.account_id=? AND e.kind='DEPOSIT'`, b.ID).Scan(&facts); err != nil {
				t.Fatal(err)
			}
			t.Logf("deposit margin facts=%d", facts)
			if !early {
				applyDiffSplits(t, e, "audit13-history", []string{"2"})
			}
			e.reopen()
			audit11Check(t, e, b.ID, "1144996", "1144996", "0", "0.00")
		})
	}
}

func TestMarginCollateralTransferBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit13MarginMove(t, e, e.acc.ID, b.ID, "100")
	audit12Deposit(t, e, b.ID)
	// The deposit observed a losing position and irrevocably added 6000 collateral.
	var collateral string
	if err := e.store.DB.QueryRow(`SELECT amount_jpy FROM margin_collateral_events WHERE account_id=?`, b.ID).Scan(&collateral); err != nil {
		t.Fatal(err)
	}
	t.Logf("observed added collateral=%s", collateral)
	applyDiffSplits(t, e, "audit13-collateral-basis", []string{"2"})
	e.reopen()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ret := "nil"
	if d.ReturnPercent != nil {
		ret = *d.ReturnPercent
	}
	t.Logf("total/funding/pnl/TWR=%s/%s/%s/%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, ret)
	if len(d.MarginPositions) != 1 {
		t.Fatalf("expected one margin position, got %d", len(d.MarginPositions))
	}
	for _, p := range d.MarginPositions {
		since := "nil"
		if p.SinceTransferPNLJPY != nil {
			since = *p.SinceTransferPNLJPY
		}
		t.Logf("qty=%s dep=%s transferValue=%s equity=%s sinceTransfer=%s", p.QuantityS, p.DepositJPYS, p.TransferredValueJPYS, p.EquityJPY, since)
		if p.TransferredValueJPYS != "51003.6712328767123288" {
			t.Errorf("canonical transfer basis 15000 +30000 PNL +6007.671... fresh collateral -3.8356... as-of fee =51003.6712..., actual %s", p.TransferredValueJPYS)
		}
		if p.SinceTransferPNLJPY == nil || *p.SinceTransferPNLJPY != "0" {
			t.Errorf("unchanged post-transfer price must since-transfer PNL0, actual %s", since)
		}
	}
}
