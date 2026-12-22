package application

import (
	"context"
	"fmt"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit15Move(t *testing.T, e *testEnv, from, to, pid, qty string) {
	t.Helper()
	if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: from, ToAccountID: to, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: qty}}}, nil); err != nil {
		t.Fatal(err)
	}
}
func audit15Tick(e *testEnv) { e.setNow(e.now.Add(time.Minute)); e.quote("800") }
func TestMultiLotSourceTransferFlow(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprint(early), func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			original := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if early {
				applyDiffSplits(t, e, "audit15", []string{"2"})
			}
			audit15Move(t, e, e.acc.ID, b.ID, original, "200")
			returned := audit13MarginPID(t, e, b.ID)
			audit15Tick(e)
			audit15Move(t, e, b.ID, e.acc.ID, returned, "100")
			// A now owns an untouched lot plus a distinct returned lot, same origin.
			ps, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
			var returnID string
			for _, p := range ps {
				if p.TransferCount > 0 {
					returnID = p.ID
				}
			}
			audit15Tick(e)
			audit15Move(t, e, e.acc.ID, b.ID, returnID, "100")
			if !early {
				applyDiffSplits(t, e, "audit15", []string{"2"})
			}
			e.reopen()
			t.Logf("A\n%s\nB\n%s", diffSnapshot(t, e, e.acc.ID), diffSnapshot(t, e, b.ID))
			// A gained 600000 before any transfer; all subsequent quotes stay800.
			// First A transfer canonical equity90000; return45000; retransfer45000.
			// A final total2510000, funding1910000, profit600000, TWR30.00.
			d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
			if err != nil {
				t.Fatal(err)
			}
			if d.ReturnPercent == nil {
				t.Error("A TWR missing")
			} else if *d.ReturnPercent != "30.00" {
				t.Errorf("A TWR want30.00 actual%s", *d.ReturnPercent)
			}
		})
	}
}

func TestMultiLotCloseCashRecipient(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprint(early), func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			original := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if early {
				applyDiffSplits(t, e, "audit15cash", []string{"2"})
			}
			audit15Move(t, e, e.acc.ID, b.ID, original, "200")
			returned := audit13MarginPID(t, e, b.ID)
			audit15Tick(e)
			audit15Move(t, e, b.ID, e.acc.ID, returned, "100")
			ps, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
			var returnID string
			for _, p := range ps {
				if p.TransferCount > 0 {
					returnID = p.ID
				}
			}
			audit15Tick(e)
			audit15Move(t, e, e.acc.ID, b.ID, returnID, "100")
			audit15Tick(e)
			audit5Trade(t, e, e.acc.ID, "SELL", "100", "CLOSE", original)
			if !early {
				applyDiffSplits(t, e, "audit15cash", []string{"2"})
			}
			e.reopen()
			t.Logf("A\n%s\nB\n%s", diffSnapshot(t, e, e.acc.ID), diffSnapshot(t, e, b.ID))
			var ac, bc string
			if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, e.acc.ID).Scan(&ac); err != nil {
				t.Fatal(err)
			}
			if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, b.ID).Scan(&bc); err != nil {
				t.Fatal(err)
			}
			if ac != "1744996" || bc != "1000000" {
				t.Errorf("close explicitly belongs A: want A1745000/B1000000 got A%s/B%s", ac, bc)
			}
		})
	}
}

func TestNegativeTransferredBasisProrates(t *testing.T) {
	for _, op := range []string{"close", "transfer"} {
		t.Run(op, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			original := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.quote("600")
			audit15Move(t, e, e.acc.ID, b.ID, original, "200")
			pid := audit13MarginPID(t, e, b.ID)
			if op == "close" {
				audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", pid)
			} else {
				audit15Move(t, e, b.ID, e.acc.ID, pid, "100")
			}
			e.reopen()
			ps, err := e.store.MarginPositions(context.Background(), b.ID, false)
			if err != nil || len(ps) != 1 {
				t.Fatalf("positions %v %v", ps, err)
			}
			// Transfer equity200*(300+600-1000)=-20000; the remaining100
			// must keep half of that immutable transfer basis, namely-10000.
			if ps[0].TransferredValueJPYS != "-10000" {
				t.Errorf("remaining100 must basis-10000, got%s", ps[0].TransferredValueJPYS)
			}
			audit12Deposit(t, e, b.ID)
			d, err := e.svc.AccountDetail(context.Background(), e.user.ID, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.MarginPositions) != 1 {
				t.Fatal("missing remaining lot")
			}
			p := d.MarginPositions[0]
			if p.SinceTransferPNLJPY == nil {
				t.Error("since-transfer PNL missing")
			} else if *p.SinceTransferPNLJPY != "0" {
				t.Errorf("unchanged price + fresh collateral must since-transfer PNL0; got basis%s equity%s since%s", p.TransferredValueJPYS, p.EquityJPY, *p.SinceTransferPNLJPY)
			}
			t.Logf("%s", diffSnapshot(t, e, b.ID))
		})
	}
}

func TestLotAccrualDateDoesNotLeak(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	original := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	splitDate := e.now.Format("2006-01-02")
	if err := e.store.AccrueMarginPositions(context.Background(), e.acc.ID, e.now); err != nil {
		t.Fatal(err)
	}
	audit15Move(t, e, e.acc.ID, b.ID, original, "200")
	// Use only normal operations. Select which owner to accrue by the same
	// stable row order used by replay; no stored financial fact is altered.
	var repOwner string
	if err := e.store.DB.QueryRow(`SELECT account_id FROM margin_positions ORDER BY original_opened_at,id LIMIT 1`).Scan(&repOwner); err != nil {
		t.Fatal(err)
	}
	other := e.acc.ID
	if repOwner == e.acc.ID {
		other = b.ID
	}
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	if err := e.store.AccrueMarginPositions(context.Background(), repOwner, e.now); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit15-accrual", splitDate)
	e.reopen()
	ps, err := e.store.MarginPositions(context.Background(), other, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions %v %v", ps, err)
	}
	before := ps[0].AccruedInterestJPY
	terms := e.svc.Rules.ByMarket(rules.JP).Margin
	daily := ps[0].Quantity.Mul(ps[0].EntryPrice).Mul(terms.BuyInterestAnnual).Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
	want := before.Add(daily)
	var last string
	if err := e.store.DB.QueryRow(`SELECT interest_last_accrued_at FROM margin_positions WHERE id=?`, ps[0].ID).Scan(&last); err != nil {
		t.Fatal(err)
	}
	t.Logf("other owner qty%s interest%s last%v", ps[0].QuantityS, before, last)
	if err := e.store.AccrueMarginPositions(context.Background(), other, e.now); err != nil {
		t.Fatal(err)
	}
	ps, _ = e.store.MarginPositions(context.Background(), other, false)
	if !ps[0].AccruedInterestJPY.Equal(want) {
		t.Errorf("other lot had no Dec2 accrual; want booked interest%s including one day%s, actual%s (last%s)", want, daily, ps[0].AccruedInterestJPY, last)
	}
}

// Independent immutable-fact control: lots have different collateral, a
// specified partial close, two dated splits and two restarts.
func TestMultiSplitDistinctCollateralControl(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	original := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	day1 := e.now.Format("2006-01-02")
	audit15Move(t, e, e.acc.ID, b.ID, original, "200")
	first := audit13MarginPID(t, e, b.ID)
	audit12Deposit(t, e, b.ID)
	var coll string
	if err := e.store.DB.QueryRow(`SELECT amount_jpy FROM margin_collateral_events WHERE position_id=?`, first).Scan(&coll); err != nil {
		t.Fatal(err)
	}
	if coll != "12015.3424657534246575" {
		t.Fatalf("confirmed additional collateral expected12000, got%s", coll)
	}
	audit15Tick(e)
	audit15Move(t, e, e.acc.ID, b.ID, original, "100")
	audit15Tick(e)
	audit5Trade(t, e, b.ID, "SELL", "100", "CLOSE", first)
	audit5Split(t, e, "audit15-multi-1", day1)
	e.reopen()
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("400")
	audit5Split(t, e, "audit15-multi-2", e.now.Format("2006-01-02"))
	e.reopen()
	ps, err := e.store.MarginPositions(context.Background(), b.ID, false)
	if err != nil || len(ps) != 2 {
		t.Fatalf("want two distinctlots, got%v %v", ps, err)
	}
	var seenFirst, seenSecond bool
	for _, p := range ps {
		if p.QuantityS != "200" || p.EntryPriceS != "250" {
			t.Errorf("want qty200 entry250 got%s/%s", p.QuantityS, p.EntryPriceS)
		}
		if p.DepositJPYS == "21007.6712328767123287" && p.TransferredValueJPYS == "51003.6712328767123287" {
			seenFirst = true
		}
		if p.DepositJPYS == "15000" && p.TransferredValueJPYS == "44996" {
			seenSecond = true
		}
	}
	if !seenFirst || !seenSecond {
		t.Errorf("must retain as-of fee-adjusted individual collateral/basis, got%v", ps)
	}
	var cash string
	if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, b.ID).Scan(&cash); err != nil {
		t.Fatal(err)
	}
	if cash != "1138988.6575342465753425" {
		t.Errorf("cash includes observed as-of collateral12015.342... and canonical close51003.835...; got%s", cash)
	}
}
