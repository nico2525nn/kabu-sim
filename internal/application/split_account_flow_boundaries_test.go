package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit11Check(t *testing.T, e *testEnv, account, total, funding, pnl, ret string) {
	t.Helper()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, account)
	if err != nil {
		t.Fatal(err)
	}
	r := "nil"
	if d.ReturnPercent != nil {
		r = *d.ReturnPercent
	}
	t.Logf("actual total/funding/pnl/return=%s/%s/%s/%s; expected %s/%s/%s/%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, r, total, funding, pnl, ret)
	if d.TotalAssetsJPY != total || d.FundingJPY != funding || d.InvestmentPNLJPY != pnl || r != ret {
		t.Errorf("unexpected financial result")
	}
}
func TestLateSplitCloseThenDeposit(t *testing.T) {
	for _, qty := range []string{"100", "1000"} {
		t.Run(qty, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			ex := e.now.Format("2006-01-02")
			audit5Trade(t, e, e.acc.ID, "SELL", qty, "CLOSE", p)
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("100000", money.JPY), nil); err != nil {
				t.Fatal(err)
			}
			audit5Split(t, e, "audit11-close-deposit", ex)
			e.reopen()
			// qty100/1000 closes settle as-of financing before the
			// late split. The closed slice's fee rounds the cash leg by 1 JPY.
			wantTotal, wantPNL := "2699923", "599923"
			if qty == "1000" {
				wantTotal, wantPNL = "2699924", "599924"
			}
			audit11Check(t, e, e.acc.ID, wantTotal, "2100000", wantPNL, "30.00")
		})
	}
}

func TestSpotLateSplitFlowBoundaries(t *testing.T) {
	for _, kind := range []string{"deposit", "transfer"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			e.fullBuy("1000", "MARKET", "", "", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			ex := e.now.Format("2006-01-02")
			if kind == "deposit" {
				if _, err := e.svc.Deposit(context.Background(), e.user.ID, e.acc.ID, money.Must("100000", money.JPY), nil); err != nil {
					t.Fatal(err)
				}
			} else {
				b := audit10B(t, e)
				_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			audit5Split(t, e, "audit11-spot-"+kind, ex)
			e.reopen()
			if kind == "deposit" {
				audit11Check(t, e, e.acc.ID, "2700000", "2100000", "600000", "30.00")
			} else {
				audit11Check(t, e, e.acc.ID, "2520000", "1920000", "600000", "30.00")
			}
		})
	}
}

func TestRecipientCloseDepositBeforeLateSplit(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	audit10Move(t, e, b, p)
	ps, err := e.store.MarginPositions(ctx, b.ID, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("recipient positions: %v %v", ps, err)
	}
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", ps[0].ID)
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit11-recipient-close", ex)
	e.reopen()
	// Canonical transfer basis45k; close at unchanged800 releases the same45k.
	// Recipient never earned/lost anything: equity=funding=1m+45k+100k, return0.
	audit11Check(t, e, b.ID, "1144996", "1144996", "0", "0.00")
	audit11Check(t, e, e.acc.ID, "2554927", "1955004", "599923", "30.00")
}
