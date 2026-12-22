package application

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// The source boundary must use the transfer-time canonical equity (2,600,000
// before / 2,555,000 after), not the old 1,800,000/1,790,000 snapshot plus a
// flow delta. Later deposit, cash trade and price move are then ordinary TWR
// periods on top of the corrected boundary.
func TestSourceTWRLaterFlowsExact(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p)
	audit5Split(t, e, "audit10-source-later", e.now.Format("2006-01-02"))
	e.reopen()
	d0, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d0.TotalAssetsJPY != "2554927" || d0.FundingJPY != "1955004" || d0.InvestmentPNLJPY != "599923" ||
		d0.ReturnPercent == nil || *d0.ReturnPercent != "30.00" {
		t.Fatalf("canonical source boundary = total%s funding%s pnl%s return%v, want 2554927/1955004/599923/30.00",
			d0.TotalAssetsJPY, d0.FundingJPY, d0.InvestmentPNLJPY, d0.ReturnPercent)
	}

	if _, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	d, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "2854927" || d.FundingJPY != "2055004" || d.InvestmentPNLJPY != "799923" {
		t.Fatalf("source after later flows = total%s funding%s pnl%s, want 2854927/2055004/799923",
			d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
	}
	// The transfer boundary factor is 2.6m/2m = 1.30; the deposit boundary
	// base is 2.555m and the final base is 2.655m.
	total, _ := decimal.NewFromString(d.TotalAssetsJPY)
	baseAfterDeposit, _ := decimal.NewFromString(d0.TotalAssetsJPY)
	baseAfterDeposit = baseAfterDeposit.Add(decimal.NewFromInt(100000))
	wantFactor := decimal.RequireFromString("1.30").Mul(total.Div(baseAfterDeposit)).
		Sub(decimal.NewFromInt(1)).Mul(decimal.NewFromInt(100)).Round(4).StringFixed(2)
	if d.ReturnPercent == nil || *d.ReturnPercent != wantFactor {
		t.Fatalf("source TWR = %v, want %s", d.ReturnPercent, wantFactor)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.ReturnPercent == nil || *restarted.ReturnPercent != wantFactor {
		t.Fatalf("restart changed source TWR: %v, want %s", restarted.ReturnPercent, wantFactor)
	}
}

// Deposit, cash trade and price move happen before the late split is
// discovered. The correction must still evaluate the transfer and deposit
// boundaries at their recorded prices, not at the later current price.
func TestLateCorrectionAfterLaterFlowsUsesHistoricalBoundaries(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p)
	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: b.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	audit5Split(t, e, "audit10-late-after-flows", e.now.Add(-time.Hour).Format("2006-01-02"))
	e.reopen()
	d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "1164996" || d.FundingJPY != "1144996" || d.InvestmentPNLJPY != "20000" ||
		d.ReturnPercent == nil || *d.ReturnPercent != "1.75" {
		t.Fatalf("late correction after later flows = total%s funding%s pnl%s return%v, want 1164996/1144996/20000/1.75",
			d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, d.ReturnPercent)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.TotalAssetsJPY != d.TotalAssetsJPY || restarted.FundingJPY != d.FundingJPY ||
		restarted.ReturnPercent == nil || *restarted.ReturnPercent != "1.75" {
		t.Fatalf("restart changed late-correction state: %+v", restarted)
	}
}

// Nonpositive recorded transfer values are valid facts. The recipient must
// still be restated to the canonical basis, and the source must retain its
// genuine TWR for both the negative (-10,000) and zero cases.
func TestNonpositiveSourceAndDestinationExact(t *testing.T) {
	cases := []struct {
		price         string
		sourceTotal   string
		sourceFunding string
		sourcePNL     string
		sourceReturn  string
		recvTotal     string
	}{
		{price: "600", sourceTotal: "2174927", sourceFunding: "1975004", sourcePNL: "199923", sourceReturn: "10.00", recvTotal: "1024996"},
		{price: "700", sourceTotal: "2364927", sourceFunding: "1965004", sourcePNL: "399923", sourceReturn: "20.00", recvTotal: "1034996"},
	}
	for _, c := range cases {
		t.Run(c.price, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			ctx := context.Background()
			b := audit10B(t, e)
			p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote(c.price)
			audit10Move(t, e, b, p)
			audit5Split(t, e, "audit10-nonpositive-extra-"+c.price, e.now.Format("2006-01-02"))
			e.reopen()
			a, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
			if err != nil {
				t.Fatal(err)
			}
			d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if a.TotalAssetsJPY != c.sourceTotal || a.FundingJPY != c.sourceFunding ||
				a.InvestmentPNLJPY != c.sourcePNL || a.ReturnPercent == nil || *a.ReturnPercent != c.sourceReturn {
				t.Fatalf("source price%s = total%s funding%s pnl%s return%v, want %s/%s/%s/%s",
					c.price, a.TotalAssetsJPY, a.FundingJPY, a.InvestmentPNLJPY, a.ReturnPercent,
					c.sourceTotal, c.sourceFunding, c.sourcePNL, c.sourceReturn)
			}
			if d.TotalAssetsJPY != c.recvTotal || d.FundingJPY != c.recvTotal ||
				d.InvestmentPNLJPY != "0" || d.ReturnPercent == nil || *d.ReturnPercent != "0.00" {
				t.Fatalf("recipient price%s = total%s funding%s pnl%s return%v, want %s/%s/0/0.00",
					c.price, d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, d.ReturnPercent, c.recvTotal, c.recvTotal)
			}
		})
	}
}

// Two independent origins in one transfer must both contribute to the
// recipient's boundary and later flows; the performance-adjustment key cannot
// collapse them.
func TestTwoOriginsLaterFlowsExact(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	p1 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	p2 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p1, p2)
	a, err := e.store.UpsertCorporateAction(ctx, action("audit10-two-origins-extra", "SPLIT", e.now.Format("2006-01-02"), "", "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ApplyCorporateAction(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	d0, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d0.TotalAssetsJPY != "1089992" || d0.FundingJPY != "1089992" ||
		d0.InvestmentPNLJPY != "0" || d0.ReturnPercent == nil || *d0.ReturnPercent != "0.00" {
		t.Fatalf("two-origin boundary = total%s funding%s pnl%s return%v, want 1089992/1089992/0/0.00",
			d0.TotalAssetsJPY, d0.FundingJPY, d0.InvestmentPNLJPY, d0.ReturnPercent)
	}
	src, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	srcRet := "nil"
	if src.ReturnPercent != nil {
		srcRet = *src.ReturnPercent
	}
	if src.TotalAssetsJPY != "3109854" || src.FundingJPY != "1910008" ||
		src.InvestmentPNLJPY != "1199846" || srcRet != "59.99" {
		t.Fatalf("two-origin source = total%s funding%s pnl%s return%s, want 3109854/1910008/1199846/59.99",
			src.TotalAssetsJPY, src.FundingJPY, src.InvestmentPNLJPY, srcRet)
	}

	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: b.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalAssetsJPY != "1219992" || d.FundingJPY != "1189992" || d.InvestmentPNLJPY != "30000" ||
		d.ReturnPercent == nil || *d.ReturnPercent != "2.52" {
		t.Fatalf("two-origin later flows = total%s funding%s pnl%s return%v, want 1219992/1189992/30000/2.52",
			d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, d.ReturnPercent)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.ReturnPercent == nil || *restarted.ReturnPercent != "2.52" {
		t.Fatalf("restart changed two-origin TWR: %v", restarted.ReturnPercent)
	}
}

// Both origins' historical boundaries must be corrected independently even
// when deposit, trade and price move were recorded before the late split.
func TestTwoOriginsLateCorrectionAfterLaterFlows(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b := audit10B(t, e)
	p1 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	p2 := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	audit10Move(t, e, b, p1, p2)
	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: b.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	audit5Split(t, e, "audit10-two-origins-late", e.now.Add(-time.Hour).Format("2006-01-02"))
	e.reopen()
	d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	lateRet := "nil"
	if d.ReturnPercent != nil {
		lateRet = *d.ReturnPercent
	}
	if d.TotalAssetsJPY != "1219993" || d.FundingJPY != "1189992" || d.InvestmentPNLJPY != "30001" ||
		lateRet != "2.52" {
		t.Fatalf("two-origin late correction = total%s funding%s pnl%s return%s, want 1219993/1189992/30001/2.52",
			d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, lateRet)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.ReturnPercent == nil || *restarted.ReturnPercent != "2.52" {
		t.Fatalf("restart changed two-origin late TWR: %v", restarted.ReturnPercent)
	}
}
