package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// Canonical day2 principal is 950000 after a 2:1 split and CLOSE100.
// One day1 fee of 1000000*r/365 allocates 95% to the remaining1900;
// day2 fee must use 950000*r/365, irrespective of split discovery time.
func TestLateSplitAfterNextDayAccrual(t *testing.T) {
	for _, side := range []string{"BUY", "SELL"} {
		for _, early := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/early_%v", side, early), func(t *testing.T) {
				e := newEnv(t, rules.Full, "1000")
				pid := audit5Trade(t, e, e.acc.ID, side, "1000", "OPEN", "")
				e.setNow(e.now.Add(24 * time.Hour))
				e.quote("500")
				ex := e.now.Format("2006-01-02")
				if early {
					audit5Split(t, e, "audit17-day2", ex)
				}
				closeSide := "SELL"
				if side == "SELL" {
					closeSide = "BUY"
				}
				audit5Trade(t, e, e.acc.ID, closeSide, "100", "CLOSE", pid)
				e.setNow(e.now.Add(24 * time.Hour))
				e.quote("500")
				if err := e.store.AccrueMarginPositions(context.Background(), e.acc.ID, e.now); err != nil {
					t.Fatal(err)
				}
				if !early {
					audit5Split(t, e, "audit17-day2", ex)
				}
				e.reopen()
				p, err := e.store.MarginPosition(context.Background(), pid)
				if err != nil {
					t.Fatal(err)
				}
				terms := e.svc.Rules.ByMarket(rules.JP).Margin
				rate := terms.BuyInterestAnnual
				if side == "SELL" {
					rate = terms.BorrowFeeAnnual
				}
				oneDay := decimal.NewFromInt(1000000).Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
				want := oneDay.Mul(decimal.RequireFromString("0.95")).Add(decimal.NewFromInt(950000).Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount))))
				got := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY)
				if !got.Sub(want).Abs().LessThan(decimal.RequireFromString("0.000000000001")) {
					t.Errorf("day2 canonical1900@500 financing want%s actual%s (qty%s entry%s)", want, got, p.Quantity, p.EntryPrice)
				}
				// Repeating maintenance after restart must neither repair by double charging nor lose another day.
				if err := e.store.AccrueMarginPositions(context.Background(), e.acc.ID, e.now); err != nil {
					t.Fatal(err)
				}
				audit5Trade(t, e, e.acc.ID, closeSide, "1900", "CLOSE", pid)
				d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
				if err != nil {
					t.Fatal(err)
				}
				firstCloseFee := oneDay.Mul(decimal.RequireFromString("0.05"))
				expectedCash := decimal.NewFromInt(2000000).Sub(firstCloseFee.Round(0)).Sub(want.Round(0)).String()
				if d.TotalAssetsJPY != expectedCash {
					t.Errorf("unchanged canonical500 liquidation want cash%s actual%s", expectedCash, d.TotalAssetsJPY)
				}
			})
		}
	}
}

// Accrual before/after a transfer flow must produce the same return on all
// preexisting source/recipient lots. Cash and a selected margin lot can be
// transferred in one normal command, magnifying misattributed return periods.
func TestUntouchedLotsAtTransferBoundary(t *testing.T) {
	for _, recipient := range []bool{false, true} {
		t.Run(fmt.Sprintf("recipient_%v", recipient), func(t *testing.T) {
			run := func(preaccrue bool) string {
				e := newEnv(t, rules.Full, "1000")
				b := audit10B(t, e)
				selected := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				owner := e.acc.ID
				if recipient {
					owner = b.ID
				}
				audit5Trade(t, e, owner, "BUY", "1000", "OPEN", "")
				e.setNow(e.now.Add(3 * 24 * time.Hour))
				e.quote("1000")
				if preaccrue {
					if err := e.store.AccrueMarginPositions(context.Background(), owner, e.now); err != nil {
						t.Fatal(err)
					}
				}
				_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: e.acc.ID, ToAccountID: b.ID,
					Cash:   []storage.TransferCash{{Currency: money.JPY, Amount: "1300000"}},
					Margin: []storage.TransferMargin{{PositionID: selected, Quantity: "1000"}},
				}, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := e.store.AccrueMarginPositions(context.Background(), owner, e.now); err != nil {
					t.Fatal(err)
				}
				e.reopen()
				d, err := e.svc.AccountDetail(context.Background(), e.user.ID, owner)
				if err != nil {
					t.Fatal(err)
				}
				if d.ReturnPercent == nil {
					t.Fatal("missing return")
				}
				t.Logf("preaccrue%v owner%s total%s funding%s pnl%s return%s", preaccrue, owner, d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, *d.ReturnPercent)
				return *d.ReturnPercent
			}
			control, got := run(true), run(false)
			// Source owns two1000000 principals for3 days: 460.2739726/2000000
			// =0.0230137%, rounded-0.02. Recipient owns one1000000 principal for
			// 3 days:230.1369863/1000000=0.0230137%, likewise-0.02. No fee or price
			// changes occur after the instantaneous transfer boundary.
			const want = "-0.02"
			if control != want {
				t.Errorf("independent hand-derived control expected%s actual%s", want, control)
			}
			if got != want {
				t.Errorf("same price/time and financing, transfer/maintenance order changed TWR: expected%s actual%s", want, got)
			}
		})
	}
}

// Verify immediate/late split equality after a partial transfer and day2
// maintenance. Aggregate interest is invariant; attribution must be lot-exact.
func TestLateSplitTransferDay2Financing(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprint(early), func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			b := audit10B(t, e)
			pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("500")
			ex := e.now.Format("2006-01-02")
			if early {
				audit5Split(t, e, "audit17-move-day2", ex)
			}
			audit15Move(t, e, e.acc.ID, b.ID, pid, "100")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("500")
			for _, a := range []string{e.acc.ID, b.ID} {
				if err := e.store.AccrueMarginPositions(context.Background(), a, e.now); err != nil {
					t.Fatal(err)
				}
			}
			if !early {
				audit5Split(t, e, "audit17-move-day2", ex)
			}
			e.reopen()
			ps, err := e.store.MarginPositions(context.Background(), b.ID, false)
			if err != nil || len(ps) != 1 {
				t.Fatalf("%v %v", ps, err)
			}
			// 100 canonical shares carry day1 5% fee plus day2 50000 notional fee.
			want := decimal.NewFromInt(100000).Mul(e.svc.Rules.ByMarket(rules.JP).Margin.BuyInterestAnnual).Div(decimal.NewFromInt(365))
			if !ps[0].AccruedInterestJPY.Sub(want).Abs().LessThan(decimal.RequireFromString("0.000000000001")) {
				t.Errorf("recipient100@500 day1+day2 financing want%s actual%s", want, ps[0].AccruedInterestJPY)
			}
		})
	}
}
