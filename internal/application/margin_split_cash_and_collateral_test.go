package application

import (
	"context"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestSplitBeforeOpeningIsNotReapplied(t *testing.T) {
	e := newEnv(t, rules.Full, "500")
	audit5Split(t, e, "old-split-before-opening", e.now.Add(-24*time.Hour).Format("2006-01-02"))
	audit5Trade(t, e, e.acc.ID, "BUY", "400", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("250")
	audit5Split(t, e, "second-split-after-opening", e.now.Format("2006-01-02"))
	ps, _ := e.store.MarginPositions(context.Background(), e.acc.ID, false)
	_, assets := audit5State(t, e, e.acc.ID)
	if len(ps) != 1 || ps[0].QuantityS != "800" || ps[0].EntryPriceS != "250" || assets != "2000000" {
		t.Fatalf("expected 800@250 and net2000000, got %+v assets=%s", ps, assets)
	}
}

func TestFullTransferThenLateSplitKeepsResidualInSource(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "400", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	audit5Trade(t, e, e.acc.ID, "SELL", "300", "CLOSE", pid)
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "100"}}}, nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "split-after-entire-observed-remainder-transfer", e.now.Format("2006-01-02"))
	qa, aa := audit5State(t, e, e.acc.ID)
	qb, ab := audit5State(t, e, dst.ID)
	if qa.String() != "400" || qb.String() != "100" {
		t.Fatalf("expected source400/destination100, got source%s/%s destination%s/%s", qa, aa, qb, ab)
	}
}

func TestLateSplitPreservesAdditionalCollateral(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	before, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	t.Logf("deposit after topup=%s", before[0].DepositJPYS)
	audit5Split(t, e, "split-after-additional-collateral", e.now.Format("2006-01-02"))
	after, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	_, assets := audit5State(t, e, e.acc.ID)
	// the deposit boundary now settles the whole account's unbooked
	// calendar-day financing before recording the flow, so one day's 76.712...
	// is already reflected in assets while collateral remains400000.
	if after[0].DepositJPYS != before[0].DepositJPYS || assets != "2099923" {
		t.Fatalf("expected collateral%s and fee-adjusted assets2099923, got collateral%s assets%s", before[0].DepositJPYS, after[0].DepositJPYS, assets)
	}
}

func TestCashRestatementBelongsToEachClosingAccount(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	dst, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	e.quote("1000")
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: dst.ID, Margin: []storage.TransferMargin{{PositionID: pid, Quantity: "500"}}}, nil); err != nil {
		t.Fatal(err)
	}
	bps, _ := e.store.MarginPositions(ctx, dst.ID, false)
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("500")
	audit5Trade(t, e, e.acc.ID, "SELL", "100", "CLOSE", pid)
	audit5Trade(t, e, dst.ID, "SELL", "200", "CLOSE", bps[0].ID)
	audit5Split(t, e, "split-after-both-accounts-close", e.now.Format("2006-01-02"))
	var ac, bc string
	if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, e.acc.ID).Scan(&ac); err != nil {
		t.Fatal(err)
	}
	if err := e.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, dst.ID).Scan(&bc); err != nil {
		t.Fatal(err)
	}
	t.Logf("cash A=%s B=%s", ac, bc)
	if ac != "1714996" || bc != "29992" {
		t.Fatalf("As-of financing: expected per-account cash A1714996/B29992; got A%s/B%s", ac, bc)
	}
}
