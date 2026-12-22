package application

import (
	"context"
	"fmt"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"strings"
	"testing"
	"time"
)

func audit18Split(t *testing.T, e *testEnv, key, date, ratio string) string {
	t.Helper()
	a, err := e.store.UpsertCorporateAction(context.Background(), action(key, "SPLIT", date, "", ratio, "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.store.ApplyCorporateAction(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	return a.ID
}
func audit18Accrue(t *testing.T, e *testEnv, accounts ...string) {
	t.Helper()
	for _, a := range accounts {
		if err := e.store.AccrueMarginPositions(context.Background(), a, e.now); err != nil {
			t.Fatal(err)
		}
	}
}
func audit18Raw(t *testing.T, e *testEnv, table, fields string) string {
	t.Helper()
	rows, err := e.store.DB.Query("SELECT " + fields + " FROM " + table + " ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		v := make([]string, len(cols))
		ptr := make([]any, len(cols))
		for i := range v {
			ptr[i] = &v[i]
		}
		if err := rows.Scan(ptr...); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join(v, "|"))
	}
	return strings.Join(out, "\n")
}
func TestMultiIntervalMultiSplitTransferClose(t *testing.T) {
	for _, side := range []string{"BUY", "SELL"} {
		t.Run(side, func(t *testing.T) {
			run := func(early bool) (string, string) {
				e := newEnv(t, rules.Full, "1000")
				b := audit10B(t, e)
				pid := audit5Trade(t, e, e.acc.ID, side, "1000", "OPEN", "")
				closeSide := "SELL"
				if side == "SELL" {
					closeSide = "BUY"
				}
				start := e.now
				e.setNow(start.Add(24 * time.Hour))
				e.quote("500")
				ex1 := e.now.Format("2006-01-02")
				if early {
					audit18Split(t, e, "audit18-s1", ex1, "2")
				}
				audit5Trade(t, e, e.acc.ID, closeSide, "100", "CLOSE", pid)
				e.setNow(start.Add(48 * time.Hour))
				e.quote("500")
				audit18Accrue(t, e, e.acc.ID)
				audit15Move(t, e, e.acc.ID, b.ID, pid, "400")
				e.reopen()
				e.setNow(start.Add(72 * time.Hour))
				e.quote("1000")
				ex2 := e.now.Format("2006-01-02")
				if early {
					audit18Split(t, e, "audit18-s2", ex2, "0.5")
				}
				ps, err := e.store.MarginPositions(context.Background(), b.ID, false)
				if err != nil || len(ps) != 1 {
					t.Fatalf("positions %v %v", ps, err)
				}
				audit5Trade(t, e, b.ID, closeSide, "100", "CLOSE", ps[0].ID)
				e.setNow(start.Add(96 * time.Hour))
				e.quote("1000")
				audit18Accrue(t, e, e.acc.ID, b.ID)
				for _, a := range []string{e.acc.ID, b.ID} {
					if _, err := e.svc.Deposit(context.Background(), e.user.ID, a, money.Must("100000", money.JPY), nil); err != nil {
						t.Fatal(err)
					}
				}
				raw := audit18Raw(t, e, "margin_accrual_events", "id,position_id,account_id,interest_jpy,borrow_jpy,operation_seq,accrued_at")
				fills := audit18Raw(t, e, "fills", "id,quantity,price,settled_amount_jpy,fee_jpy")
				if !early {
					audit18Split(t, e, "audit18-s1", ex1, "2")
					e.reopen()
					audit18Split(t, e, "audit18-s2", ex2, "0.5")
				}
				if got := audit18Raw(t, e, "margin_accrual_events", "id,position_id,account_id,interest_jpy,borrow_jpy,operation_seq,accrued_at"); got != raw {
					t.Error("booked accrual facts mutated")
				}
				if got := audit18Raw(t, e, "fills", "id,quantity,price,settled_amount_jpy,fee_jpy"); got != fills {
					t.Error("settled fill facts mutated")
				}
				terms := e.svc.Rules.ByMarket(rules.JP).Margin
				rate := terms.BuyInterestAnnual
				if side == "SELL" {
					rate = terms.BorrowFeeAnnual
				}
				k := rate.Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
				for _, ac := range []struct{ a, principal string }{{e.acc.ID, "3000000"}, {b.ID, "400000"}} {
					ps, err := e.store.MarginPositions(context.Background(), ac.a, false)
					if err != nil || len(ps) != 1 {
						t.Fatalf("positions %v %v", ps, err)
					}
					got := ps[0].AccruedInterestJPY.Add(ps[0].AccruedBorrowJPY)
					want := decimal.RequireFromString(ac.principal).Mul(k)
					if got.Sub(want).Abs().GreaterThan(decimal.RequireFromString("0.000000001")) {
						t.Errorf("early=%v canonical remaining cost want%s actual%s", early, want, got)
					}
				}
				// Effective append-only cost history includes the costs released by both closes.
				hist := decimal.Zero
				for _, table := range []string{"margin_accrual_events", "margin_accrual_restatements"} {
					fields := "interest_jpy,borrow_jpy"
					if table == "margin_accrual_restatements" {
						fields = "interest_delta_jpy,borrow_delta_jpy"
					}
					rows, err := e.store.DB.Query("SELECT " + fields + " FROM " + table)
					if err != nil {
						t.Fatal(err)
					}
					for rows.Next() {
						var i, b string
						if err := rows.Scan(&i, &b); err != nil {
							t.Fatal(err)
						}
						hist = hist.Add(decimal.RequireFromString(i)).Add(decimal.RequireFromString(b))
					}
					rows.Close()
				}
				if want := decimal.NewFromInt(3750000).Mul(k); hist.Sub(want).Abs().GreaterThan(decimal.RequireFromString("0.000000001")) {
					t.Errorf("effective booked financing history expected%s actual%s", want, hist)
				}
				// Repeated discovery, booked-date maintenance and restart preserve all economic state and audit restatements.
				a0, b0 := diffSnapshot(t, e, e.acc.ID), diffSnapshot(t, e, b.ID)
				rest := audit18Raw(t, e, "margin_accrual_restatements", "action_id,event_id,origin_position_id,account_id,interest_delta_jpy,borrow_delta_jpy,applied_at")
				audit18Split(t, e, "audit18-s1", ex1, "2")
				audit18Split(t, e, "audit18-s2", ex2, "0.5")
				audit18Accrue(t, e, e.acc.ID, b.ID)
				e.reopen()
				if got := audit18Raw(t, e, "margin_accrual_restatements", "action_id,event_id,origin_position_id,account_id,interest_delta_jpy,borrow_delta_jpy,applied_at"); got != rest {
					t.Error("repeat split mutated append-only restatement history")
				}
				if a0 != diffSnapshot(t, e, e.acc.ID) || b0 != diffSnapshot(t, e, b.ID) {
					t.Error("repeat application/accrual/restart changed state")
				}
				t.Logf("early=%v source\n%s\nrecipient\n%s", early, a0, b0)
				return a0, b0
			}
			ea, eb := run(true)
			la, lb := run(false)
			if ea != la {
				t.Errorf("source early/late expected\n%s\nactual\n%s", ea, la)
			}
			if eb != lb {
				t.Errorf("recipient early/late expected\n%s\nactual\n%s", eb, lb)
			}
		})
	}
}
func TestDepositAndCashOnlyFlowAllLots(t *testing.T) {
	for _, transfer := range []bool{false, true} {
		t.Run(fmt.Sprint(transfer), func(t *testing.T) {
			run := func(pre bool) (string, string) {
				e := newEnv(t, rules.Full, "1000")
				b := audit10B(t, e)
				audit5Trade(t, e, e.acc.ID, "BUY", "500", "OPEN", "")
				audit5Trade(t, e, e.acc.ID, "SELL", "500", "OPEN", "")
				audit5Trade(t, e, b.ID, "BUY", "500", "OPEN", "")
				e.setNow(e.now.Add(3 * 24 * time.Hour))
				e.quote("1000")
				if pre {
					audit18Accrue(t, e, e.acc.ID, b.ID)
				}
				if transfer {
					_, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "200000"}}}, nil)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					for _, a := range []string{e.acc.ID, b.ID} {
						if _, err := e.svc.Deposit(context.Background(), e.user.ID, a, money.Must("200000", money.JPY), nil); err != nil {
							t.Fatal(err)
						}
					}
				}
				audit18Accrue(t, e, e.acc.ID, b.ID)
				e.reopen()
				terms := e.svc.Rules.ByMarket(rules.JP).Margin
				k := decimal.NewFromInt(500000).Mul(decimal.NewFromInt(3)).Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
				sourceFunding := int64(2200000)
				if transfer {
					sourceFunding = 1800000
				}
				for _, w := range []struct {
					account string
					funding int64
					fee     decimal.Decimal
				}{{e.acc.ID, sourceFunding, k.Mul(terms.BuyInterestAnnual.Add(terms.BorrowFeeAnnual))}, {b.ID, 1200000, k.Mul(terms.BuyInterestAnnual)}} {
					d, err := e.svc.AccountDetail(context.Background(), e.user.ID, w.account)
					if err != nil {
						t.Fatal(err)
					}
					want := decimal.NewFromInt(w.funding).Sub(w.fee).Round(0).String()
					if d.TotalAssetsJPY != want || d.ReturnPercent == nil || *d.ReturnPercent != "-0.01" {
						t.Errorf("whole-account independent assets expected%s actual%s; return expected-0.01 actual%v", want, d.TotalAssetsJPY, d.ReturnPercent)
					}
				}
				a, z := diffSnapshot(t, e, e.acc.ID), diffSnapshot(t, e, b.ID)
				t.Logf("transfer=%v preaccrue=%v source\n%s\nrecipient\n%s", transfer, pre, a, z)
				return a, z
			}
			ea, eb := run(true)
			la, lb := run(false)
			if ea != la || eb != lb {
				t.Errorf("whole-account financing order dependence expected\n%s\n%s\nactual\n%s\n%s", ea, eb, la, lb)
			}
		})
	}
}

func TestUSOriginalFXAndVersionedFinancing(t *testing.T) {
	for _, side := range []string{"BUY", "SELL"} {
		t.Run(side, func(t *testing.T) {
			run := func(early bool) string {
				e := newEnv(t, rules.Full, "1000")
				ctx := context.Background()
				e.setNow(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC))
				in, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NASDAQ", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
				if err != nil {
					t.Fatal(err)
				}
				e.inst = in
				quote := func(price string) {
					if err := e.store.UpsertQuote(ctx, storage.Quote{InstrumentID: in.ID, Price: decimal.RequireFromString(price), Currency: money.USD, MarketTime: e.now, ProviderTime: e.now, ReceivedAt: e.now, Source: "audit18", PriceBasis: "TRADED"}, "{}"); err != nil {
						t.Fatal(err)
					}
				}
				quote("10")
				pid := audit5Trade(t, e, e.acc.ID, side, "1000", "OPEN", "")
				terms := e.svc.Rules.ByMarket(rules.US).Margin
				rate := terms.BuyInterestAnnual
				if side == "SELL" {
					rate = terms.BorrowFeeAnnual
				}
				e.setNow(e.now.Add(24 * time.Hour))
				quote("5")
				ex := e.now.Format("2006-01-02")
				apply := func() {
					a, err := e.store.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: "audit18-us", InstrumentID: in.ID, ActionType: "SPLIT", ExDate: ex, Ratio: decimal.NewFromInt(2), Currency: money.USD, Status: "VERIFIED", Source: "test"})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
						t.Fatal(err)
					}
				}
				if early {
					apply()
				}
				closeSide := "SELL"
				if side == "SELL" {
					closeSide = "BUY"
				}
				audit5Trade(t, e, e.acc.ID, closeSide, "100", "CLOSE", pid)
				// A future rule profile and current FX must not rewrite this lot's financing terms.
				e.svc.Rules.Version = "audit18-new"
				e.svc.Rules.US.Margin.BuyInterestAnnual = decimal.RequireFromString("0.9")
				e.svc.Rules.US.Margin.BorrowFeeAnnual = decimal.RequireFromString("0.8")
				if err := e.store.SaveRuleProfile(e.svc.Rules); err != nil {
					t.Fatal(err)
				}
				e.store.Rules = e.svc.Rules
				if err := e.store.SetFX(ctx, decimal.NewFromInt(170), e.now.Format(time.RFC3339), "test"); err != nil {
					t.Fatal(err)
				}
				e.setNow(e.now.Add(48 * time.Hour))
				quote("5")
				audit18Accrue(t, e, e.acc.ID)
				if !early {
					apply()
				}
				e.reopen()
				p, err := e.store.MarginPosition(ctx, pid)
				if err != nil {
					t.Fatal(err)
				}
				want := decimal.NewFromInt(4275000).Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
				got := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY)
				if got.Sub(want).Abs().GreaterThan(decimal.RequireFromString("0.000000001")) {
					t.Errorf("early=%v USD9500*originalFX150*3days*oldrate/daycount expected%s actual%s", early, want, got)
				}
				t.Logf("early=%v financing=%s", early, got)
				return diffSnapshot(t, e, e.acc.ID)
			}
			early, late := run(true), run(false)
			if early != late {
				t.Errorf("US immediate/late expected\n%s\nactual\n%s", early, late)
			}
		})
	}
}
