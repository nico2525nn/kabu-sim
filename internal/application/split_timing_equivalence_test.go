package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type diffState struct {
	a, b string
	pids []string
}

type diffScenario struct {
	name    string
	splits  []string
	prepare func(t *testing.T, e *testEnv) diffState
	before  func(t *testing.T, e *testEnv, st diffState)
	after   func(t *testing.T, e *testEnv, st diffState)
}

func applyDiffSplits(t *testing.T, e *testEnv, name string, splits []string) {
	t.Helper()
	ex := e.now.Format("2006-01-02")
	for i, ratio := range splits {
		a, err := e.store.UpsertCorporateAction(context.Background(), action(
			fmt.Sprintf("%s-split-%d", name, i), "SPLIT", ex, "", ratio, "0"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.ApplyCorporateAction(context.Background(), a.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func diffSnapshot(t *testing.T, e *testEnv, accountID string) string {
	t.Helper()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, accountID)
	if err != nil {
		t.Fatal(err)
	}
	ret := "nil"
	if d.ReturnPercent != nil {
		ret = *d.ReturnPercent
	}
	lines := []string{fmt.Sprintf("account total=%s funding=%s pnl=%s return=%s negative=%s",
		d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, ret, d.NegativeEquityJPY)}
	rows, err := e.store.DB.Query(`SELECT currency,amount FROM cash_balances WHERE account_id=? ORDER BY currency`, accountID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var ccy, amt string
		if err := rows.Scan(&ccy, &amt); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		lines = append(lines, "cash "+ccy+"="+amt)
	}
	rows.Close()
	rows, err = e.store.DB.Query(`SELECT instrument_id,quantity,avg_cost,cost_basis_native,transferred_quantity,transferred_value_jpy
		FROM holdings WHERE account_id=? AND quantity<>'0' ORDER BY instrument_id`, accountID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var instrument, qty, avg, basis, tq, tv string
		if err := rows.Scan(&instrument, &qty, &avg, &basis, &tq, &tv); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("spot %s qty=%s avg=%s basis=%s tq=%s tv=%s", instrument, qty, avg, basis, tq, tv))
	}
	rows.Close()
	rows, err = e.store.DB.Query(`SELECT instrument_id,side,quantity,entry_price,deposit_jpy,accrued_interest_jpy,accrued_borrow_jpy,
		transferred_value_jpy,transfer_count,COALESCE(interest_last_accrued_at,'') FROM margin_positions WHERE account_id=? AND status='OPEN'`, accountID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var instrument, side, qty, entry, dep, ai, ab, tv, lastAccrual string
		var count int
		if err := rows.Scan(&instrument, &side, &qty, &entry, &dep, &ai, &ab, &tv, &count, &lastAccrual); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("margin %s %s qty=%s entry=%s deposit=%s ai=%s ab=%s tv=%s count=%d lastAccrual=%s",
			instrument, side, qty, entry, dep, ai, ab, tv, count, lastAccrual))
	}
	rows.Close()
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func runDifferential(t *testing.T, sc diffScenario, early bool) (string, string) {
	t.Helper()
	e := newEnv(t, rules.Full, "1000")
	st := sc.prepare(t, e)
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	if early {
		applyDiffSplits(t, e, sc.name, sc.splits)
	}
	if sc.before != nil {
		sc.before(t, e, st)
	}
	if !early {
		applyDiffSplits(t, e, sc.name, sc.splits)
	}
	if sc.after != nil {
		sc.after(t, e, st)
	}
	e.reopen()
	a := diffSnapshot(t, e, st.a)
	b := ""
	if st.b != "" {
		b = diffSnapshot(t, e, st.b)
	}
	return a, b
}

func assertDifferential(t *testing.T, sc diffScenario) {
	t.Helper()
	earlyA, earlyB := runDifferential(t, sc, true)
	lateA, lateB := runDifferential(t, sc, false)
	if earlyA != lateA {
		t.Fatalf("%s early/late source differ\n--- early ---\n%s\n--- late ---\n%s", sc.name, earlyA, lateA)
	}
	if earlyB != lateB {
		t.Fatalf("%s early/late recipient differ\n--- early ---\n%s\n--- late ---\n%s", sc.name, earlyB, lateB)
	}
}

func TestDifferentialImmediateVsLateSplit(t *testing.T) {
	closeSpot := func(t *testing.T, e *testEnv, accountID, qty string) {
		t.Helper()
		if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{
			AccountID: accountID, InstrumentID: e.inst.ID, Side: "SELL", Quantity: qty,
			Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	deposit := func(t *testing.T, e *testEnv, accountID, amount string) {
		t.Helper()
		if _, err := e.svc.Deposit(context.Background(), e.user.ID, accountID, money.Must(amount, money.JPY), nil); err != nil {
			t.Fatal(err)
		}
	}
	closeMargin := func(t *testing.T, e *testEnv, accountID, pid, qty string) {
		t.Helper()
		audit5Trade(t, e, accountID, "SELL", qty, "CLOSE", pid)
	}
	tick := func(e *testEnv) { e.setNow(e.now.Add(time.Minute)) }
	accrue := func(t *testing.T, e *testEnv, account string) {
		t.Helper()
		if err := e.store.AccrueMarginPositions(context.Background(), account, e.now); err != nil {
			t.Fatal(err)
		}
	}
	marginPositions := func(t *testing.T, e *testEnv, accountID string) []storage.MarginPosition {
		t.Helper()
		ps, err := e.store.MarginPositions(context.Background(), accountID, false)
		if err != nil {
			t.Fatal(err)
		}
		return ps
	}
	audit10MoveQty := func(t *testing.T, e *testEnv, from, to, qty string) {
		t.Helper()
		ps := marginPositions(t, e, from)
		if len(ps) == 0 {
			t.Fatal("source has no margin position")
		}
		if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
			FromAccountID: from, ToAccountID: to,
			Margin: []storage.TransferMargin{{PositionID: ps[0].ID, Quantity: qty}},
		}, nil); err != nil {
			t.Fatal(err)
		}
	}

	scenarios := []diffScenario{
		{
			name:   "spot_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				return diffState{a: e.acc.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) { deposit(t, e, st.a, "100000") },
		},
		{
			name:   "spot_sell_then_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				return diffState{a: e.acc.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeSpot(t, e, st.a, "100")
				deposit(t, e, st.a, "100000")
			},
		},
		{
			name:   "spot_later_trade_and_price",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				return diffState{a: e.acc.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) { deposit(t, e, st.a, "100000") },
			after: func(t *testing.T, e *testEnv, st diffState) {
				if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{
					AccountID: st.a, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
					Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
				}, nil); err != nil {
					t.Fatal(err)
				}
				e.setNow(e.now.Add(time.Hour))
				e.quote("900")
			},
		},
		{
			name:   "spot_full_sell_then_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				return diffState{a: e.acc.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeSpot(t, e, st.a, "1000")
				tick(e)
				deposit(t, e, st.a, "100000")
			},
		},
		{
			name:   "spot_reverse_full_close",
			splits: []string{"0.5"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				return diffState{a: e.acc.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) { closeSpot(t, e, st.a, "500") },
		},
		{
			name:   "spot_transfer_sell_same_time",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: st.a, ToAccountID: st.b,
					Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}},
				}, nil); err != nil {
					t.Fatal(err)
				}
				closeSpot(t, e, st.b, "100")
			},
		},
		{
			name:   "spot_transfer_close_then_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				e.fullBuy("1000", "MARKET", "", "", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: st.a, ToAccountID: st.b,
					Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}},
				}, nil); err != nil {
					t.Fatal(err)
				}
				tick(e)
				closeSpot(t, e, st.b, "100")
				tick(e)
				deposit(t, e, st.b, "100000")
			},
		},
		{
			name:   "margin_long_partial_close_then_cash_transfer",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "100")
				tick(e)
				if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: st.a, ToAccountID: st.b,
					Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "100000"}},
				}, nil); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:   "margin_long_full_close",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				return diffState{a: e.acc.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "1000")
				tick(e)
				deposit(t, e, st.a, "100000")
			},
		},
		{
			name:   "margin_short_partial_close_then_cash_transfer",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "SELL", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				audit5Trade(t, e, st.a, "BUY", "100", "CLOSE", st.pids[0])
				tick(e)
				if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: st.a, ToAccountID: st.b,
					Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "100000"}},
				}, nil); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:   "margin_short_close_1000_then_cash_transfer",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "SELL", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				audit5Trade(t, e, st.a, "BUY", "1000", "CLOSE", st.pids[0])
				tick(e)
				if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{
					FromAccountID: st.a, ToAccountID: st.b,
					Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "100000"}},
				}, nil); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:   "margin_transfer_then_recipient_close_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				audit10Move(t, e, storage.Account{ID: st.b}, st.pids[0])
				ps := marginPositions(t, e, st.b)
				if len(ps) == 0 {
					t.Fatal("recipient has no margin position")
				}
				closeMargin(t, e, st.b, ps[0].ID, "100")
				deposit(t, e, st.b, "100000")
			},
		},
		{
			name:   "margin_day2_fee_then_partial_close",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				return diffState{a: e.acc.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				accrue(t, e, st.a)
			},
			after: func(t *testing.T, e *testEnv, st diffState) {
				e.setNow(e.now.Add(24 * time.Hour))
				e.quote("500")
				accrue(t, e, st.a)
				closeMargin(t, e, st.a, st.pids[0], "100")
			},
		},
		{
			name:   "margin_day2_fee_then_partial_transfer",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				accrue(t, e, st.a)
			},
			after: func(t *testing.T, e *testEnv, st diffState) {
				e.setNow(e.now.Add(24 * time.Hour))
				e.quote("500")
				accrue(t, e, st.a)
				accrue(t, e, st.b)
				audit10MoveQty(t, e, st.a, st.b, "100")
			},
		},
		{
			name:   "margin_full_transfer_return_then_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				audit10MoveQty(t, e, st.a, st.b, "200")
				tick(e)
				ps := marginPositions(t, e, st.b)
				if len(ps) == 0 {
					t.Fatal("recipient has no margin position")
				}
				closeMargin(t, e, st.b, ps[0].ID, "100")
				tick(e)
				audit10MoveQty(t, e, st.b, st.a, "100")
				tick(e)
				deposit(t, e, st.b, "100000")
			},
		},
		{
			name:   "margin_close_then_transfer_same_time",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "100")
				audit10Move(t, e, storage.Account{ID: st.b}, st.pids[0])
			},
		},
		{
			name:   "two_origins_transfer_close_deposit",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p1 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				e.setNow(e.now.Add(time.Minute))
				p2 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				e.setNow(e.now.Add(24 * time.Hour))
				b := audit10B(t, e)
				return diffState{a: e.acc.ID, b: b.ID, pids: []string{p1, p2}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				// runDifferential already advanced to the split day; the two
				// origins were opened one minute apart before that.
				audit10Move(t, e, storage.Account{ID: st.b}, st.pids...)
				ps := marginPositions(t, e, st.b)
				if len(ps) == 0 {
					t.Fatal("recipient has no margin positions")
				}
				for _, p := range ps {
					if p.Quantity.IsPositive() {
						closeMargin(t, e, st.b, p.ID, p.Quantity.String())
					}
				}
				tick(e)
				deposit(t, e, st.b, "100000")
			},
		},
		{
			name:   "margin_later_trade_and_price",
			splits: []string{"2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				return diffState{a: e.acc.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "1000")
				tick(e)
				deposit(t, e, st.a, "100000")
				if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{
					AccountID: st.a, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
					Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
				}, nil); err != nil {
					t.Fatal(err)
				}
				e.setNow(e.now.Add(time.Hour))
				e.quote("900")
			},
		},
		{
			name:   "reverse_then_forward_splits",
			splits: []string{"2", "0.5"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				return diffState{a: e.acc.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "1000")
				tick(e)
				deposit(t, e, st.a, "100000")
			},
		},
		{
			name:   "multiple_forward_splits",
			splits: []string{"2", "2"},
			prepare: func(t *testing.T, e *testEnv) diffState {
				p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
				return diffState{a: e.acc.ID, pids: []string{p}}
			},
			before: func(t *testing.T, e *testEnv, st diffState) {
				closeMargin(t, e, st.a, st.pids[0], "1000")
				tick(e)
				deposit(t, e, st.a, "100000")
			},
		},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			assertDifferential(t, sc)
		})
	}
}
