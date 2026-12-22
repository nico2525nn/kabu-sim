package application

import (
	"context"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

func TestShortBracketHasExits(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	_, os, fs, err := e.svc.PlaceFull(context.Background(), e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000", TakeProfitPrice: "900", StopLossPrice: "1100"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(os) != 3 {
		t.Fatalf("short bracket accepted: orders=%d fills=%d; expected parent+2 exits", len(os), len(fs))
	}
}
func TestPositionInheritsOrderProfile(t *testing.T) {
	e := newEnv(t, rules.Full, "1100")
	ctx := context.Background()
	_, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "LIMIT", LimitPrice: "1000", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	old := os[0].RuleVersion
	e.svc.Rules.Version = "NEXT"
	e.svc.Rules.JP.Margin.BuyInterestAnnual = decimal.RequireFromString("0.9")
	if err := e.store.SaveRuleProfile(e.svc.Rules); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quote("1000")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	if ps[0].RuleVersion != old {
		t.Fatalf("old order=%s position=%s", old, ps[0].RuleVersion)
	}
}
func TestSourceTimeBeforeAcceptanceCannotFill(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH", Type: "LIMIT", LimitPrice: "900", Quantity: "100"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := e.store.Quote(ctx, e.inst.ID)
	e.now = e.now.Add(time.Minute)
	e.svc.Now = func() time.Time { return e.now }
	q.Price = decimal.NewFromInt(850)
	q.MarketTime = e.now.Add(-2 * time.Minute)
	q.ReceivedAt = e.now
	q.Stale = false
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	o, _ := e.store.Order(ctx, os[0].ID)
	if o.Status == "FILLED" {
		t.Fatalf("order accepted %s filled from older source %s", o.AcceptedAt, q.MarketTime)
	}
}
func TestOCOForcedPathRejectsStale(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	e.fullBuy("100", "MARKET", "", "", "")
	_, os, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "SELL", Product: "CASH", Effect: "CLOSE", Type: "OCO", LimitPrice: "1100", StopPrice: "900", Quantity: "100"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.quote("1200")
	e.now = e.now.Add(time.Minute)
	e.quote("800")
	q, _ := e.store.Quote(ctx, e.inst.ID)
	q.Stale = true
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, q); err != nil {
		t.Fatal(err)
	}
	for _, o := range os {
		fresh, _ := e.store.Order(ctx, o.ID)
		if fresh.Status == "FILLED" {
			t.Fatalf("stale OCO leg filled %s", fresh.ExitKind)
		}
	}
}
func TestPrioritySubscriptionsRotate(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	for i := 0; i < 205; i++ {
		id := "US:" + decimal.NewFromInt(int64(i)).String()
		_, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: id, Market: rules.US, LocalSymbol: id, ProviderSymbol: id, Name: id, Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.store.CreateAlert(ctx, e.user.ID, id, id, "ABOVE", "10", nil); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		ids, _, _, err := e.store.SubscriptionSelection(ctx, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			seen[id] = true
		}
	}
	if len(seen) != 205 {
		t.Fatalf("priority refreshed=%d/205", len(seen))
	}
}
func TestTransferredPartialKeepsSourceBasis(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	_, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "MARGIN", Effect: "OPEN", Type: "MARKET", Quantity: "1000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := e.store.MarginPositions(ctx, e.acc.ID, false)
	p := ps[0]
	b, err := e.svc.CreateAccount(ctx, e.user.ID, "b", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.svc.CreateAccount(ctx, e.user.ID, "c", rules.Full, money.Must("0", money.JPY), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: e.acc.ID, ToAccountID: b.ID, Margin: []storage.TransferMargin{{PositionID: p.ID, Quantity: "1000"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Transfer(ctx, e.user.ID, storage.TransferInput{FromAccountID: b.ID, ToAccountID: c.ID, Margin: []storage.TransferMargin{{PositionID: p.ID, Quantity: "500"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.AccountDetail(ctx, e.user.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.MarginPositions[0].SinceTransferPNLJPY == nil || *d.MarginPositions[0].SinceTransferPNLJPY != "0" {
		t.Fatalf("unchanged price partial retransfer pnl=%v basis=%s equity=%s", d.MarginPositions[0].SinceTransferPNLJPY, d.MarginPositions[0].TransferredValueJPYS, d.MarginPositions[0].EquityJPY)
	}
}
func TestConversionSpreadHasJPYUnits(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	q, err := e.svc.ConvertQuote(context.Background(), money.JPY, money.USD, decimal.NewFromInt(10000))
	if err != nil {
		t.Fatal(err)
	}
	actualCost := decimal.NewFromInt(10000).Sub(decimal.RequireFromString(q.ToAmount).Mul(decimal.NewFromInt(150))).Round(0)
	if !decimal.RequireFromString(q.SpreadJPY).Equal(actualCost) {
		t.Fatalf("quoted spread=%s JPY actual spread=%s JPY toAmount=%s USD", q.SpreadJPY, actualCost, q.ToAmount)
	}
}
