package application

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func audit19EqualSummary(t *testing.T, e *testEnv, sum AccountSummary) AccountDetail {
	t.Helper()
	d, err := e.svc.AccountDetail(context.Background(), e.user.ID, e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(sum)
	b, _ := json.Marshal(d.AccountSummary)
	if string(a) != string(b) {
		t.Fatalf("deposit/detail mismatch\ndeposit=%s\ndetail=%s", a, b)
	}
	overview, err := e.svc.Accounts(context.Background(), e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Accounts) != 1 {
		t.Fatal("unexpected accounts")
	}
	c, _ := json.Marshal(overview.Accounts[0])
	if string(a) != string(c) {
		t.Fatalf("deposit/GET overview account mismatch\ndeposit=%s\nGET=%s", a, c)
	}
	return d
}

func audit19Quote(t *testing.T, e *testEnv, in storage.Instrument, price string, at time.Time) {
	t.Helper()
	if err := e.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: in.ID, Price: decimal.RequireFromString(price), Currency: in.Currency, MarketTime: at, ProviderTime: at, ReceivedAt: e.now, Source: "review19-cache", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
}

// These controls compare the new transaction snapshot to both public read models
// at a fixed clock, then check valuation with separate cash/position arithmetic.
func TestSummaryMixedMarketsAndCache(t *testing.T) {
	for _, scenario := range []string{"fresh", "cached", "missing-equity-quote", "missing-fx"} {
		for _, keyed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/keyed=%v", scenario, keyed), func(t *testing.T) {
				ctx := context.Background()
				e := newEnv(t, rules.Full, "1000")
				jp := e.inst
				e.fullBuy("100", "MARKET", "", "", "")
				audit5Trade(t, e, e.acc.ID, "BUY", "100", "OPEN", "")
				audit5Trade(t, e, e.acc.ID, "SELL", "100", "OPEN", "")
				e.setNow(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC))
				us, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NASDAQ", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
				if err != nil {
					t.Fatal(err)
				}
				e.inst = us
				audit19Quote(t, e, us, "10", e.now)
				e.fullBuy("10", "MARKET", "", "", "")
				audit5Trade(t, e, e.acc.ID, "BUY", "100", "OPEN", "")
				audit5Trade(t, e, e.acc.ID, "SELL", "100", "OPEN", "")
				old := e.svc.Rules
				e.svc.Rules.Version = "review19-new"
				e.svc.Rules.JP.Margin.BuyInterestAnnual = decimal.RequireFromString(".9")
				e.svc.Rules.US.Margin.BuyInterestAnnual = decimal.RequireFromString(".8")
				if err := e.store.SaveRuleProfile(e.svc.Rules); err != nil {
					t.Fatal(err)
				}
				e.store.Rules = e.svc.Rules
				e.setNow(e.now.Add(24 * time.Hour))
				qt := e.now
				if scenario == "cached" {
					qt = qt.Add(-24 * time.Hour)
				}
				audit19Quote(t, e, jp, "1200", qt)
				audit19Quote(t, e, us, "12", qt)
				if err := e.store.SetFX(ctx, decimal.NewFromInt(170), qt.Format(time.RFC3339), "review19"); err != nil {
					t.Fatal(err)
				}
				if scenario == "missing-equity-quote" {
					if _, err := e.store.DB.Exec("DELETE FROM quotes WHERE instrument_id=?", jp.ID); err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "missing-fx" {
					if _, err := e.store.DB.Exec("DELETE FROM quotes WHERE instrument_id='FX:USDJPY'"); err != nil {
						t.Fatal(err)
					}
				}
				amount := money.Must("10", money.USD)
				if scenario == "missing-fx" {
					amount = money.Must("1700", money.JPY)
				}
				var sum AccountSummary
				if keyed {
					sum, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, amount, &storage.IdemCommand{Key: "review19-summary", Hash: "fixedhash", Method: "POST", Path: "/deposit"})
				} else {
					sum, err = e.svc.Deposit(ctx, e.user.ID, e.acc.ID, amount, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				d := audit19EqualSummary(t, e, sum)
				fx := decimal.NewFromInt(170)
				if scenario == "missing-fx" {
					fx = decimal.NewFromInt(1)
				}
				jpPrice := decimal.NewFromInt(1200)
				if scenario == "missing-equity-quote" {
					jpPrice = decimal.NewFromInt(1000)
				}
				wantHold := jpPrice.Mul(decimal.NewFromInt(100)).Add(decimal.NewFromInt(120).Mul(fx)).Round(0)
				// Full trading capitalizes execution fees in average cost.
				wantPNL := decimal.Zero
				for _, h := range d.Holdings {
					price, rate := jpPrice, decimal.NewFromInt(1)
					if h.Market == rules.US {
						price, rate = decimal.NewFromInt(12), fx
					}
					wantPNL = wantPNL.Add(h.Quantity.Mul(price.Sub(h.AvgCost)).Mul(rate).Round(0))
				}
				if sum.HoldingsValueJPY != wantHold.String() || sum.HoldingsPNLJPY != wantPNL.String() {
					t.Fatalf("spot independent expected value%s pnl%s got%s/%s", wantHold, wantPNL, sum.HoldingsValueJPY, sum.HoldingsPNLJPY)
				}
				wantTotal := wantHold
				for _, c := range d.Cash {
					wantTotal = wantTotal.Add(decimal.RequireFromString(c.ValueJPY))
				}
				margin := decimal.Zero
				for _, p := range d.MarginPositions {
					price := jpPrice
					rate := decimal.NewFromInt(1)
					if p.Market == rules.US {
						price = decimal.NewFromInt(12)
						rate = fx
					}
					pnl := price.Sub(p.EntryPrice).Mul(p.Quantity).Mul(rate)
					if p.Side == "SHORT" {
						pnl = pnl.Neg()
					}
					equity := p.DepositJPY.Add(pnl).Sub(p.AccruedInterestJPY).Sub(p.AccruedBorrowJPY)
					margin = margin.Add(equity)
					terms := old.ByMarket(p.Market).Margin
					annual := terms.BuyInterestAnnual
					if p.Side == "SHORT" {
						annual = terms.BorrowFeeAnnual
					}
					principal := p.EntryPrice.Mul(p.Quantity)
					if p.Currency == money.USD {
						principal = principal.Mul(decimal.NewFromInt(150))
					}
					fee := principal.Mul(annual).Div(decimal.NewFromInt(int64(terms.InterestDayCount)))
					if p.AccruedInterestJPY.Add(p.AccruedBorrowJPY).Sub(fee).Abs().GreaterThan(decimal.RequireFromString(".000000001")) {
						t.Fatalf("versioned financing expected%s got%s/%s", fee, p.AccruedInterestJPY, p.AccruedBorrowJPY)
					}
				}
				if sum.MarginEquityJPY != margin.Round(0).String() || sum.TotalAssetsJPY != wantTotal.Add(margin).Round(0).String() {
					t.Fatalf("independent total mismatch margin%s total%s got%s/%s", margin, wantTotal.Add(margin), sum.MarginEquityJPY, sum.TotalAssetsJPY)
				}
				if sum.FundingJPY != "2001700" {
					t.Fatalf("funding expected2001700 got%s", sum.FundingJPY)
				}
				wantAsOf := qt
				if scenario == "missing-fx" {
					wantAsOf = e.now
				}
				if !sum.Valuation.AsOf.Equal(wantAsOf) {
					t.Fatalf("asOf expected%s got%s", wantAsOf, sum.Valuation.AsOf)
				}
				wantFallback := scenario == "missing-equity-quote" || scenario == "missing-fx"
				if sum.Valuation.FallbackUsed != wantFallback {
					t.Fatalf("fallback want%v got%+v", wantFallback, sum.Valuation)
				}
				if wantFallback && sum.Valuation.FallbackNote == "" {
					t.Fatal("missing explicit fallback note")
				}
				t.Logf("assets=%s spot=%s margin=%s funding=%s return=%v fallback=%v fx=%s", sum.TotalAssetsJPY, sum.HoldingsValueJPY, sum.MarginEquityJPY, sum.FundingJPY, *sum.ReturnPercent, sum.Valuation.FallbackUsed, sum.Valuation.FXRate)
			})
		}
	}
}

func TestSummaryCollateralTopUp(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		t.Run(string(market), func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, rules.Full, "1000")
			qty := "1000"
			current := "700"
			if market == rules.US {
				e.setNow(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC))
				us, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NASDAQ", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
				if err != nil {
					t.Fatal(err)
				}
				e.inst = us
				audit19Quote(t, e, us, "10", e.now)
				current = "7"
			}
			pid := audit5Trade(t, e, e.acc.ID, "BUY", qty, "OPEN", "")
			p, err := e.store.MarginPosition(ctx, pid)
			if err != nil {
				t.Fatal(err)
			}
			audit19Quote(t, e, e.inst, current, e.now)
			terms := e.svc.Rules.ByMarket(market).Margin
			rate := decimal.NewFromInt(1)
			if market == rules.US {
				rate = decimal.NewFromInt(150)
			}
			exposure := decimal.RequireFromString(current).Mul(p.Quantity).Mul(rate)
			pnl := decimal.RequireFromString(current).Sub(p.EntryPrice).Mul(p.Quantity).Mul(rate)
			required := terms.MaintenanceRate.Mul(exposure).Sub(p.DepositJPY.Add(pnl))
			budget := decimal.NewFromInt(500000)
			want := decimal.Min(required, budget)
			sum, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("500000", money.JPY), nil)
			if err != nil {
				t.Fatal(err)
			}
			d := audit19EqualSummary(t, e, sum)
			after, err := e.store.MarginPosition(ctx, pid)
			if err != nil {
				t.Fatal(err)
			}
			if !after.DepositJPY.Sub(p.DepositJPY).Equal(want) {
				t.Fatalf("topup expected%s got%s", want, after.DepositJPY.Sub(p.DepositJPY))
			}
			if sum.TotalAssetsJPY != decimal.NewFromInt(2500000).Add(pnl).String() || len(d.MarginPositions) != 1 {
				t.Fatalf("topup conservation total=%s pnl=%s", sum.TotalAssetsJPY, pnl)
			}
			t.Logf("topup=%s post-deposit=%s total=%s", want, after.DepositJPY, sum.TotalAssetsJPY)
		})
	}
}

func TestSummaryNegativeEquityReset(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, rules.Full, "1000")
	audit5Trade(t, e, e.acc.ID, "BUY", "5000", "OPEN", "")
	e.setNow(e.now.Add(time.Minute))
	e.quote("780")
	if _, _, _, err := e.svc.checkMargin(ctx, e.acc); err != nil {
		t.Fatal(err)
	}
	e.setNow(e.now.Add(4 * 24 * time.Hour))
	e.quote("100")
	if _, _, forced, err := e.svc.checkMargin(ctx, e.acc); err != nil || forced != 1 {
		t.Fatalf("forced=%d err=%v", forced, err)
	}
	ms, err := e.store.MarginState(ctx, e.acc.ID)
	if err != nil || !ms.NegativeEquityJPY.IsPositive() {
		t.Fatalf("expected deficit %+v err%v", ms, err)
	}
	first, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("1000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	audit19EqualSummary(t, e, first)
	if first.NegativeEquityJPY == "0" || !decimal.RequireFromString(first.TotalAssetsJPY).IsNegative() {
		t.Fatalf("small deposit incorrectly cleared deficit: %+v", first)
	}
	second, err := e.svc.Deposit(ctx, e.user.ID, e.acc.ID, money.Must("5000000", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	audit19EqualSummary(t, e, second)
	if second.NegativeEquityJPY != "0" || decimal.RequireFromString(second.TotalAssetsJPY).IsNegative() {
		t.Fatalf("replenishment failed to clear deficit: %+v", second)
	}
	t.Logf("small-deposit total=%s retained-deficit=%s; replenished total=%s deficit=%s", first.TotalAssetsJPY, first.NegativeEquityJPY, second.TotalAssetsJPY, second.NegativeEquityJPY)
}
