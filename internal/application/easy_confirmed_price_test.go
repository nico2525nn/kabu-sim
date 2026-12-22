package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// A quote that moved far between the confirmation and the submit must be
// re-confirmed, never filled silently.
func TestEasyOrderRejectsPriceThatMovedAfterConfirmation(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy"}
	est, err := e.svc.EstimateOrder(ctx, e.user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if est.Price != "1000" || est.Quantity != "10" {
		t.Fatalf("estimate price=%s qty=%s", est.Price, est.Quantity)
	}
	cashBefore, _ := e.store.AvailableCash(ctx, e.acc.ID, money.JPY)

	e.now = e.now.Add(30 * time.Second)
	e.quote("1250")
	confirmed := in
	confirmed.ExpectedPrice = est.Price
	_, order, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, confirmed, nil)
	if appErrCode(err) != "PRICE_CHANGED" || order.ID != "" || fill.ID != "" {
		t.Fatalf("moved price must be rejected: err=%v order=%q fill=%q", err, order.ID, fill.ID)
	}
	if cashAfter, _ := e.store.AvailableCash(ctx, e.acc.ID, money.JPY); !cashAfter.Equal(cashBefore) {
		t.Fatalf("rejected command changed cash: %s -> %s", cashBefore, cashAfter)
	}
	if orders, _, _ := e.svc.Orders(ctx, e.user.ID, e.acc.ID, nil, 10, ""); len(orders) != 0 {
		t.Fatalf("rejected command left orders: %+v", orders)
	}

	// Re-confirming the new price fills exactly what the second review showed.
	again, err := e.svc.EstimateOrder(ctx, e.user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	confirmed.ExpectedPrice = again.Price
	_, _, fill, err = e.svc.PlaceEasy(ctx, e.user.ID, confirmed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !fill.Price.Equal(decimal.NewFromInt(1250)) || fill.Quantity.String() != again.Quantity {
		t.Fatalf("fill price=%s qty=%s, confirmed %s x %s", fill.Price, fill.Quantity, again.Price, again.Quantity)
	}
}

func TestEasyUSOrderRejectsFXThatMovedAfterConfirmation(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	us, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS",
		LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	e.setNow(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)) // Monday 10:00 ET
	e.quoteAt(us.ID, "100")
	_ = e.store.SetFX(ctx, decimal.NewFromInt(150), e.now.Format(time.RFC3339), "test")
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: us.ID, Side: "BUY", AmountJPY: "100000", Type: "easy", SettlementCurrency: "JPY"}
	est, err := e.svc.EstimateOrder(ctx, e.user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if est.FXRate != "150.25" { // mid 150 + buy spread
		t.Fatalf("estimate fx=%s", est.FXRate)
	}

	e.now = e.now.Add(time.Minute)
	_ = e.store.SetFX(ctx, decimal.NewFromInt(155), e.now.Format(time.RFC3339), "test")
	confirmed := in
	confirmed.ExpectedPrice, confirmed.ExpectedFXRate = est.Price, est.FXRate
	if _, _, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, confirmed, nil); appErrCode(err) != "PRICE_CHANGED" || fill.ID != "" {
		t.Fatalf("moved FX must be rejected: err=%v fill=%q", err, fill.ID)
	}

	again, err := e.svc.EstimateOrder(ctx, e.user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	confirmed.ExpectedPrice, confirmed.ExpectedFXRate = again.Price, again.FXRate
	_, _, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, confirmed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fill.Quantity.String() != again.Quantity {
		t.Fatalf("fill qty=%s, confirmed %s", fill.Quantity, again.Quantity)
	}
}

func appErrCode(err error) string {
	var ae *storage.AppError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func TestEasyOrderUsesSourceAgeAndCanUseClosingQuoteAfterHours(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	e.svc.EasyMaxQuoteAge = 7 * 24 * time.Hour
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy", ExpectedPrice: "1000"}
	initial := e.now

	e.setNow(initial.Add(31 * time.Minute))
	quote, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	quote.ReceivedAt = e.now
	if err := e.store.UpsertQuote(ctx, quote, "{}"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, in, nil); appErrCode(err) != "QUOTE_STALE" {
		t.Fatalf("re-received old regular-session quote: %v", err)
	}

	e.setNow(initial.Add(8 * time.Hour))
	quote.MarketTime, quote.ProviderTime = initial.Add(5*time.Hour+30*time.Minute), initial.Add(5*time.Hour+30*time.Minute)
	quote.ReceivedAt = e.now.Add(-time.Minute)
	if err := e.store.UpsertQuote(ctx, quote, "{}"); err != nil {
		t.Fatal(err)
	}
	_, _, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, in, nil)
	if err != nil || !fill.QuoteTime.Equal(quote.ReceivedAt) {
		t.Fatalf("closing quote unavailable or lost its actual receipt timestamp: %+v %v", fill, err)
	}

	e.setNow(e.now.Add(8 * 24 * time.Hour))
	quote.ReceivedAt = e.now
	if err := e.store.UpsertQuote(ctx, quote, "{}"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, in, nil); appErrCode(err) != "QUOTE_STALE" {
		t.Fatalf("re-received expired closing quote: %v", err)
	}
}

func TestEasyCommandReplaysItsReceiptBeforeReadingNewQuote(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy", ExpectedPrice: "1000"}
	key := &storage.IdemCommand{Key: "confirmed", Hash: "original", Method: "POST", Path: "/api/v1/orders/easy"}
	_, order, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, in, key)
	if err != nil {
		t.Fatal(err)
	}
	e.quote("1250")
	estimate, replayOrder, replayFill, err := e.svc.PlaceEasy(ctx, e.user.ID, in, key)
	if err != nil || replayOrder.ID != order.ID || replayFill.ID != fill.ID || estimate.Price != "1000" {
		t.Fatalf("replay did not return original fill: estimate=%s order=%s fill=%s err=%v", estimate.Price, replayOrder.ID, replayFill.ID, err)
	}
	key.Hash = "different"
	if _, _, _, err := e.svc.PlaceEasy(ctx, e.user.ID, in, key); appErrCode(err) != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("different command under the same key: %v", err)
	}
}

func TestEasyCommandRechecksPriceInsideCommit(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy", ExpectedPrice: "1000"}
	quote, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	quote.Price = decimal.NewFromInt(1250)
	moved := false
	// The first service-clock read is just after the preflight loaded the
	// equity quote. Simulate the provider replacing it before commit.
	e.svc.Now = func() time.Time {
		if !moved {
			moved = true
			if err := e.store.UpsertQuote(ctx, quote, "{}"); err != nil {
				t.Fatal(err)
			}
		}
		return e.now
	}
	if _, _, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, in, nil); appErrCode(err) != "PRICE_CHANGED" || fill.ID != "" || !moved {
		t.Fatalf("order filled after the quote moved: %v (%+v)", err, fill)
	}
}

// Live prices tick every second. A small move fills at the latest price, for the
// quantity that price buys, whether it came before the order or during it.
func TestEasyOrderFillsAtTheLatestPriceAfterASmallMove(t *testing.T) {
	for _, tc := range []struct {
		price  string
		during bool
		code   string
	}{
		{"1005", false, ""}, {"995", false, ""}, {"1005", true, ""}, {"1005.1", false, "PRICE_CHANGED"}, {"994.9", true, "PRICE_CHANGED"},
	} {
		e := newEnv(t, rules.Easy, "1000")
		ctx := context.Background()
		in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", AmountJPY: "10000", Type: "easy", ExpectedPrice: "1000"}
		quote, err := e.store.Quote(ctx, e.inst.ID)
		if err != nil {
			t.Fatal(err)
		}
		quote.Price = decimal.RequireFromString(tc.price)
		move := func() {
			if err := e.store.UpsertQuote(ctx, quote, "{}"); err != nil {
				t.Fatal(err)
			}
		}
		if tc.during {
			moved := false
			e.svc.Now = func() time.Time {
				if !moved {
					moved = true
					move()
				}
				return e.now
			}
		} else {
			move()
		}
		view, order, fill, err := e.svc.PlaceEasy(ctx, e.user.ID, in, nil)
		if appErrCode(err) != tc.code {
			t.Fatalf("%+v: %v", tc, err)
		}
		if tc.code != "" {
			continue
		}
		want := decimal.NewFromInt(10000).Div(quote.Price).RoundFloor(6)
		if !fill.Price.Equal(quote.Price) || !fill.Quantity.Equal(want) || !order.Quantity.Equal(want) || view.Price != tc.price {
			t.Errorf("%+v: filled %s x %s (view %s), want %s x %s", tc, fill.Price, fill.Quantity, view.Price, quote.Price, want)
		}
	}
}
