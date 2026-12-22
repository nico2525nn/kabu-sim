package application

import (
	"context"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestPortfolioUsesRecordedDatesAndActualExecutions(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	e.setNow(time.Date(2026, 11, 30, 14, 59, 59, 999500000, time.UTC))
	e.quote("1000")
	e.easyBuy("100000")
	if err := e.svc.CapturePortfolioSnapshots(ctx); err != nil {
		t.Fatal(err)
	}
	// Two online days later, the missing date stays missing even though
	// prices and principal have changed.
	e.setNow(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
	e.quote("1200")
	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("250000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, OrderInput{
		AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Type: "easy", SellAll: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	got, err := e.svc.PortfolioAnalytics(ctx, e.user.ID, "1m")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 2 || got.History[0].Date != "2026-11-30" || got.History[1].Date != "2026-12-02" {
		t.Fatalf("history filled a gap or lost a recorded day: %+v", got.History)
	}
	if got.History[0].TotalAssetsJPY != "2000000" || got.History[1].TotalAssetsJPY != "2270000" ||
		got.History[1].FundingJPY != "2250000" || got.History[1].InvestmentPNLJPY != "20000" || got.LastCompleteDay != "2026-11-30" {
		t.Fatalf("incorrect valuations: %+v", got.History)
	}
	want := []storage.PortfolioActivity{
		{Date: "2026-11-30", BuyFills: 1}, {Date: "2026-12-02", SellFills: 1},
	}
	if len(got.Activity) != 2 || got.Activity[0] != want[0] || got.Activity[1] != want[1] {
		t.Fatalf("activity on the wrong date or side: %+v", got.Activity)
	}
	if len(got.Allocation) != 3 || got.Allocation[0].ValueJPY != "2270000" || got.Allocation[1].ValueJPY != "0" {
		t.Fatalf("allocation disagrees with equity: %+v", got.Allocation)
	}
}

func TestPortfolioIsOwnerScopedAndTransfersKeepAggregateFunding(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	to, err := e.svc.CreateAccount(ctx, e.user.ID, "another", rules.Easy, money.Must("450000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.Register(ctx, RegisterInput{Email: "other@example.test", Password: "another example P9", Mode: rules.Easy, InitialFunds: "9000000"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{
		FromAccountID: e.acc.ID, ToAccountID: to.ID, Cash: []storage.TransferCash{{Currency: money.JPY, Amount: "700000"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CapturePortfolioSnapshots(ctx); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.AddDate(0, 0, 40))
	own, err := e.svc.PortfolioAnalytics(ctx, e.user.ID, "3m")
	if err != nil || len(own.History) != 2 || own.History[1].FundingJPY != "2450000" || own.History[1].TotalAssetsJPY != "2450000" {
		t.Fatalf("transfers affected aggregate or foreign assets leaked: %+v, %v", own, err)
	}
	foreign, err := e.svc.PortfolioAnalytics(ctx, other.User.ID, "1m")
	if err != nil || len(foreign.History) != 1 || foreign.History[0].TotalAssetsJPY != "9000000" {
		t.Fatalf("short window included an old sample or foreign assets: %+v, %v", foreign, err)
	}
}
