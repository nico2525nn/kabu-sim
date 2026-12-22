package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit12Spot(t *testing.T, e *testEnv, account, side, qty string) {
	t.Helper()
	if _, _, _, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: account, InstrumentID: e.inst.ID, Side: side, Quantity: qty, Product: "CASH", Effect: map[string]string{"BUY": "OPEN", "SELL": "CLOSE"}[side], Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil); err != nil {
		t.Fatal(err)
	}
}
func audit12Deposit(t *testing.T, e *testEnv, account string) {
	t.Helper()
	if _, err := e.svc.Deposit(context.Background(), e.user.ID, account, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
}

// Finding A [P1]: spotFlowFactsTx only records nonzero CURRENT holdings.
// A full recorded sell after an undiscovered split leaves no holding, although
// canonical replay must retain the other 1000 shares. A subsequent deposit
// therefore has no fact to correct. Expected 2700000/2100000/600000/30.00;
// actual 2700000/2100000/600000/27.89, after restart.
func TestSpotFullSellThenDeposit(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("1000", "MARKET", "", "", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	audit12Spot(t, e, e.acc.ID, "SELL", "1000")
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit12Deposit(t, e, e.acc.ID)
	var facts int
	if err := e.store.DB.QueryRow(`SELECT COUNT(*) FROM performance_flow_spot_facts WHERE account_id=? AND instrument_id=?`, e.acc.ID, e.inst.ID).Scan(&facts); err != nil {
		t.Fatal(err)
	}
	t.Logf("spot boundary facts after full recorded close: %d", facts)
	audit5Split(t, e, "audit12-full-sell", ex)
	e.reopen()
	audit11Check(t, e, e.acc.ID, "2700000", "2100000", "600000", "30.00")
}

// Finding B [P1]: current spot replay sorts every BUY/SELL before TRANSFER at
// equal timestamps instead of retaining operation order. Transfer100 then
// recipient sell100 succeeds normally; late split resurrects the sold shares.
func TestSpotTransferSellSameTime(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("1000", "MARKET", "", "", "")
	b := audit10B(t, e)
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	if _, err := e.svc.Transfer(context.Background(), e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Spot: []storage.TransferSpot{{InstrumentID: e.inst.ID, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	audit12Spot(t, e, b.ID, "SELL", "100")
	audit5Split(t, e, "audit12-transfer-sell", ex)
	e.reopen()
	audit11Check(t, e, b.ID, "1080000", "1080000", "0", "0.00")
	audit11Check(t, e, e.acc.ID, "2520000", "1920000", "600000", "30.00")
}

// CashBaked must offset already-applied close cash when another split is
// discovered after a deposit. All operations have defined equal quantities.
func TestCashBakedSecondSplit(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "early", false: "late"}[early], func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			ex := e.now.Format("2006-01-02")
			if early {
				applyDiffSplits(t, e, "audit12-baked", []string{"2", "2"})
			}
			audit5Trade(t, e, e.acc.ID, "SELL", "100", "CLOSE", p)
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			if !early {
				audit5Split(t, e, "audit12-baked-first", ex)
			}
			audit12Deposit(t, e, e.acc.ID)
			e.setNow(e.now.Add(time.Minute))
			e.quote("800")
			if !early {
				audit5Split(t, e, "audit12-baked-second", ex)
			}
			e.reopen()
			audit11Check(t, e, e.acc.ID, "4299923", "2100000", "2199923", "110.00")
		})
	}
}

func TestMarginCloseTransferSameTime(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	audit5Trade(t, e, e.acc.ID, "SELL", "100", "CLOSE", p)
	audit10Move(t, e, b, p)
	audit5Split(t, e, "audit12-close-transfer", ex)
	e.reopen()
	audit11Check(t, e, e.acc.ID, "2554927", "1955004", "599923", "30.00")
	audit11Check(t, e, b.ID, "1044996", "1044996", "0", "0.00")
}

func TestMovementSeqLaterTradeBeforeDiscovery(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	e.fullBuy("1000", "MARKET", "", "", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	audit12Deposit(t, e, e.acc.ID)
	// Later movements share the flow's timestamp, so movement_seq must exclude them.
	audit12Spot(t, e, e.acc.ID, "SELL", "100")
	audit12Spot(t, e, e.acc.ID, "BUY", "200")
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	audit5Split(t, e, "audit12-seq", ex)
	e.reopen()
	// Flow before 2.6m, after2.7m; subsequent holding2100 gains210k at900.
	audit11Check(t, e, e.acc.ID, "2910000", "2100000", "810000", "40.11")
}

func TestClosedCashBakedSecondSplit(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	ex := e.now.Format("2006-01-02")
	audit5Trade(t, e, e.acc.ID, "SELL", "1000", "CLOSE", p)
	audit5Split(t, e, "audit12-closed-first", ex)
	ps, err := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("%v %v", ps, err)
	}
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit5Trade(t, e, e.acc.ID, "SELL", "1000", "CLOSE", ps[0].ID)
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit12Deposit(t, e, e.acc.ID)
	audit5Split(t, e, "audit12-closed-second", ex)
	e.reopen()
	audit11Check(t, e, e.acc.ID, "4299924", "2100000", "2199924", "110.00")
}

// Finding C [P1]: spotReplayTx deletes zero balances, then the reconciliation
// iterates only the returned map. A canonical full close after a reverse split
// never clears the stale nonzero recorded holding that remains in SQLite.
func TestReverseSplitCanonicalFullClose(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "early", false: "late"}[early], func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			e.fullBuy("1000", "MARKET", "", "", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if early {
				applyDiffSplits(t, e, "audit12-reverse", []string{"0.5"})
			}
			audit12Spot(t, e, e.acc.ID, "SELL", "500")
			if !early {
				applyDiffSplits(t, e, "audit12-reverse", []string{"0.5"})
			}
			e.reopen()
			audit11Check(t, e, e.acc.ID, "1400000", "2000000", "-600000", "-30.00")
		})
	}
}

func TestCashBakedReversal(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit5Trade(t, e, e.acc.ID, "SELL", "100", "CLOSE", p)
	applyDiffSplits(t, e, "audit12-reversal-first", []string{"2"})
	e.setNow(e.now.Add(time.Minute))
	e.quote("800")
	audit12Deposit(t, e, e.acc.ID)
	applyDiffSplits(t, e, "audit12-reversal-second", []string{"0.5"})
	e.reopen()
	audit11Check(t, e, e.acc.ID, "1899923", "2100000", "-200077", "-10.00")
}
