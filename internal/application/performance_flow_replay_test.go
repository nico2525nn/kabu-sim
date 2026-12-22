package application

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// The transfer-basis correction is a restatement of the original cash flow,
// not a new deposit and not trading profit. Rebuilding the recorded flow
// boundaries must therefore preserve the source account's pre-transfer TWR,
// keep the recipient at zero before any price move/trade, and preserve later
// deposits, cash trades and price moves in the recipient's TWR.
func TestCorrectionPreservesFlowChainAndSource(t *testing.T) {
	for _, depositBeforeSplit := range []bool{true, false} {
		name := "deposit-after-split"
		if depositBeforeSplit {
			name = "deposit-before-split"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, rules.Full, "1000")
			ctx := context.Background()
			b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
			if err != nil {
				t.Fatal(err)
			}
			p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
			e.setNow(e.now.Add(24 * time.Hour))
			e.quote("800")
			if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{
				FromAccountID: e.acc.ID, ToAccountID: b.ID,
				Margin: []storage.TransferMargin{{PositionID: p, Quantity: "100"}},
			}, nil); err != nil {
				t.Fatal(err)
			}
			if depositBeforeSplit {
				if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
					t.Fatal(err)
				}
				audit5Split(t, e, "audit9-chain-before", e.now.Format("2006-01-02"))
			} else {
				audit5Split(t, e, "audit9-chain-after", e.now.Format("2006-01-02"))
				if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
					t.Fatal(err)
				}
			}
			aAfter, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
			if err != nil {
				t.Fatal(err)
			}
			bAfter, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if aAfter.FundingJPY != "1955004" || aAfter.TotalAssetsJPY != "2554927" || aAfter.InvestmentPNLJPY != "599923" {
				t.Fatalf("source after corrected transfer = total%s funding%s pnl%s, want 2554927/1955004/599923",
					aAfter.TotalAssetsJPY, aAfter.FundingJPY, aAfter.InvestmentPNLJPY)
			}
			if bAfter.FundingJPY != "1144996" || bAfter.InvestmentPNLJPY != "0" {
				t.Fatalf("recipient before any move/trade = funding%s pnl%s, want 1144996/0", bAfter.FundingJPY, bAfter.InvestmentPNLJPY)
			}
			if bAfter.ReturnPercent == nil || *bAfter.ReturnPercent != "0.00" {
				t.Fatalf("untraded recipient TWR after deposit/split = %v, want 0.00", bAfter.ReturnPercent)
			}

			// A real cash trade after the split and a later price move must be
			// retained as investment performance, not folded into the restated
			// transfer flow.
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
			if d.TotalAssetsJPY != "1164996" || d.FundingJPY != "1144996" || d.InvestmentPNLJPY != "20000" {
				t.Fatalf("recipient after trade/move = total%s funding%s pnl%s, want 1164996/1144996/20000",
					d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY)
			}
			pnl, _ := decimal.NewFromString(d.InvestmentPNLJPY)
			funding, _ := decimal.NewFromString(d.FundingJPY)
			wantReturn := pnl.Div(funding).Mul(decimal.NewFromInt(100)).Round(4).StringFixed(2)
			if d.ReturnPercent == nil || *d.ReturnPercent != wantReturn {
				t.Fatalf("recipient TWR = %v, want %s from genuine pnl/funding", d.ReturnPercent, wantReturn)
			}
			aFinal, err := e.svc.AccountDetail(ctx, e.user.ID, e.acc.ID)
			if err != nil {
				t.Fatal(err)
			}
			if aFinal.TotalAssetsJPY != "2744927" || aFinal.FundingJPY != "1955004" || aFinal.InvestmentPNLJPY != "789923" {
				t.Fatalf("source final = total%s funding%s pnl%s, want 2744927/1955004/789923",
					aFinal.TotalAssetsJPY, aFinal.FundingJPY, aFinal.InvestmentPNLJPY)
			}
			if aFinal.ReturnPercent == nil || *aFinal.ReturnPercent == "0.00" {
				t.Fatalf("source genuine P&L was lost: return=%v", aFinal.ReturnPercent)
			}

			e.reopen()
			restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if restarted.TotalAssetsJPY != d.TotalAssetsJPY || restarted.FundingJPY != d.FundingJPY ||
				restarted.InvestmentPNLJPY != d.InvestmentPNLJPY ||
				restarted.ReturnPercent == nil || d.ReturnPercent == nil || *restarted.ReturnPercent != *d.ReturnPercent {
				t.Fatalf("restart changed the corrected TWR: before=%+v after=%+v", d, restarted)
			}
		})
	}
}

// TWR must chain the period before a deposit with the period after it. The
// transfer correction changes the first boundary's base, not the later
// deposit's timing or the trading P&L between the boundaries.
func TestTWRKeepsPeriodsAcrossPriceMoveDeposit(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{
		FromAccountID: e.acc.ID, ToAccountID: b.ID,
		Margin: []storage.TransferMargin{{PositionID: p, Quantity: "100"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit9-periods", e.now.Format("2006-01-02"))
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	d1, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d1.TotalAssetsJPY != "1054996" || d1.FundingJPY != "1044996" || d1.InvestmentPNLJPY != "10000" {
		t.Fatalf("period1 = total%s funding%s pnl%s, want 1054996/1044996/10000", d1.TotalAssetsJPY, d1.FundingJPY, d1.InvestmentPNLJPY)
	}
	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("950")
	d2, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d2.TotalAssetsJPY != "1159996" || d2.FundingJPY != "1144996" || d2.InvestmentPNLJPY != "15000" {
		t.Fatalf("period2 = total%s funding%s pnl%s, want 1159996/1144996/15000", d2.TotalAssetsJPY, d2.FundingJPY, d2.InvestmentPNLJPY)
	}
	total1, _ := decimal.NewFromString(d1.TotalAssetsJPY)
	base1, _ := decimal.NewFromString(d1.FundingJPY)
	total2, _ := decimal.NewFromString(d2.TotalAssetsJPY)
	base2 := total1.Add(decimal.NewFromInt(100000))
	want := total1.Div(base1).Mul(total2.Div(base2)).Sub(decimal.NewFromInt(1)).
		Mul(decimal.NewFromInt(100)).Round(4).StringFixed(2)
	if d2.ReturnPercent == nil || *d2.ReturnPercent != want {
		t.Fatalf("period-chained TWR = %v, want %s", d2.ReturnPercent, want)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.ReturnPercent == nil || *restarted.ReturnPercent != want {
		t.Fatalf("restart changed period-chained TWR: %v, want %s", restarted.ReturnPercent, want)
	}
}

// A flow recorded after the first correction already includes that correction
// in its before/after snapshot. A later action rebuilding the chain must not
// apply the same adjustment again to that later flow.
func TestLaterFlowAfterCorrectionIsNotDoubleAdjusted(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "B", rules.Full, money.Must("1000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := audit5Trade(t, e, e.acc.ID, "BUY", "1000", "OPEN", "")
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("800")
	if _, err := e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{
		FromAccountID: e.acc.ID, ToAccountID: b.ID,
		Margin: []storage.TransferMargin{{PositionID: p, Quantity: "100"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	audit5Split(t, e, "audit9-double-1", e.now.Format("2006-01-02"))
	if _, err := e.svc.Deposit(ctx, e.user.ID, b.ID, money.Must("100000", money.JPY), nil); err != nil {
		t.Fatal(err)
	}
	d1, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d1.TotalAssetsJPY != "1144996" || d1.FundingJPY != "1144996" || d1.InvestmentPNLJPY != "0" {
		t.Fatalf("after first correction/deposit = total%s funding%s pnl%s, want 1144996/1144996/0",
			d1.TotalAssetsJPY, d1.FundingJPY, d1.InvestmentPNLJPY)
	}
	// Trade and price move before the later split: this is genuine investment
	// P&L and must survive both the second split and the performance replay.
	if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: b.ID, InstrumentID: e.inst.ID, Side: "BUY", Quantity: "100",
		Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY",
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(time.Hour))
	e.quote("900")
	dMove, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if dMove.TotalAssetsJPY != "1164996" || dMove.FundingJPY != "1144996" || dMove.InvestmentPNLJPY != "20000" ||
		dMove.ReturnPercent == nil || *dMove.ReturnPercent != "1.75" {
		t.Fatalf("pre-split trade/move = total%s funding%s pnl%s return%v, want 1165000/1145000/20000/1.75",
			dMove.TotalAssetsJPY, dMove.FundingJPY, dMove.InvestmentPNLJPY, dMove.ReturnPercent)
	}
	e.setNow(e.now.Add(24 * time.Hour))
	e.quote("900")
	audit5Split(t, e, "audit9-double-2", e.now.Format("2006-01-02"))
	e.quote("450")
	d2, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d2.TotalAssetsJPY != "1164996" || d2.FundingJPY != "1144996" || d2.InvestmentPNLJPY != "20000" {
		t.Fatalf("second rebuild double-applied a later flow: total%s funding%s pnl%s, want 1164996/1144996/20000",
			d2.TotalAssetsJPY, d2.FundingJPY, d2.InvestmentPNLJPY)
	}
	if d2.ReturnPercent == nil || *d2.ReturnPercent != "1.75" {
		t.Fatalf("second rebuild changed chained TWR: %v, want 1.75", d2.ReturnPercent)
	}
	e.reopen()
	restarted, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.TotalAssetsJPY != "1164996" || restarted.FundingJPY != "1144996" ||
		restarted.ReturnPercent == nil || *restarted.ReturnPercent != "1.75" {
		t.Fatalf("restart after second rebuild changed state: %+v", restarted)
	}
}

// A direct service retry with the same durable key must replay the original
// order/fill even though the fractional remainder no longer exists.
func TestRemainderServiceRetryReplaysWithoutSecondSale(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	e.easyBuy("10010")
	est, err := e.svc.EstimateSellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	meta := &storage.IdemCommand{Key: "r9-service-replay", Hash: "hash", Method: "POST", Path: "/sell-remainder"}
	o1, f1, err := e.svc.SellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID, "", est.Quantity, est.Price, est.ExpectedVersion, meta)
	if err != nil {
		t.Fatal(err)
	}
	o2, f2, err := e.svc.SellRemainder(ctx, e.user.ID, e.acc.ID, e.inst.ID, "", est.Quantity, est.Price, est.ExpectedVersion, meta)
	if err != nil {
		t.Fatal(err)
	}
	if o1.ID != o2.ID || f1.ID != f2.ID {
		t.Fatalf("same-key retry did not replay: order %s/%s fill %s/%s", o1.ID, o2.ID, f1.ID, f2.ID)
	}
	var sells, fills int
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM orders WHERE account_id=? AND side='SELL'`, e.acc.ID).Scan(&sells)
	_ = e.store.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=? AND side='SELL'`, e.acc.ID).Scan(&fills)
	if sells != 1 || fills != 1 {
		t.Fatalf("same-key retry executed again: sells%d fills%d, want 1/1", sells, fills)
	}
}
