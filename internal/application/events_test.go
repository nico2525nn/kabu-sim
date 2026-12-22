package application

import (
	"context"
	"testing"
	"time"

	"kabu-sim/internal/domain/rules"
)

func TestHubDeliversOnlySubscribedPricesAndOwnedEvents(t *testing.T) {
	hub := NewHub()
	portfolio := hub.SubscribeFor("u1", map[string]bool{"JP:7203": true}, false, true)
	chart := hub.SubscribeFor("u1", map[string]bool{"US:AAPL": true}, false, false)
	defer hub.Unsubscribe(portfolio)
	defer hub.Unsubscribe(chart)
	hub.Publish(Event{Type: "notification", UserID: "u2"})
	hub.Publish(Event{Type: "quote", Data: map[string]any{"instrumentId": "JP:6758"}})
	hub.Publish(Event{Type: "quote", Data: map[string]any{"instrumentId": "US:AAPL"}})
	hub.Publish(Event{Type: "notification", UserID: "u1"})
	if len(portfolio) != 1 || (<-portfolio).Type != "notification" {
		t.Fatal("portfolio received an unrelated event")
	}
	if len(chart) != 1 || (<-chart).Data["instrumentId"] != "US:AAPL" {
		t.Fatal("chart received more than its requested symbol")
	}
	hub.SetQuotes(portfolio, map[string]bool{"JP:6758": true})
	hub.Publish(Event{Type: "quote", Data: map[string]any{"instrumentId": "JP:7203"}})
	hub.Publish(Event{Type: "quote", Data: map[string]any{"instrumentId": "JP:6758"}})
	if len(portfolio) != 1 || (<-portfolio).Data["instrumentId"] != "JP:6758" {
		t.Fatal("portfolio subscription did not follow new holdings")
	}
}

func TestOrderMaintenancePublishesOnlyCommittedStatusChanges(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	openTime := e.now
	e.now = openTime.Add(-2 * time.Hour)
	e.quote("1000")
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{
		AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH",
		Type: "LIMIT", Quantity: "100", LimitPrice: "900",
	}, nil)
	if err != nil || len(orders) != 1 || orders[0].ExpiresAt == nil {
		t.Fatalf("failed to create waiting day order: %v, %+v", err, orders)
	}
	ch := e.svc.Events.SubscribeFor(e.user.ID, nil, false, true)
	defer e.svc.Events.Unsubscribe(ch)
	check := func(want string) {
		t.Helper()
		for len(ch) > 0 {
			ev := <-ch
			if ev.Type == "order.updated" && ev.Data["orderId"] == orders[0].ID && ev.Data["status"] == want {
				return
			}
		}
		t.Fatalf("no event for %s", want)
	}
	e.now = openTime
	if rep := e.svc.RunMaintenance(ctx); rep.Activated != 1 || len(rep.Errors) > 0 {
		t.Fatalf("activation: %+v", rep)
	}
	check("ACTIVE")
	e.now = orders[0].ExpiresAt.Add(time.Second)
	if rep := e.svc.RunMaintenance(ctx); rep.Expired != 1 || len(rep.Errors) > 0 {
		t.Fatalf("expiry: %+v", rep)
	}
	check("EXPIRED")
	for len(ch) > 0 {
		<-ch
	}
	e.svc.RunMaintenance(ctx)
	if len(ch) != 0 {
		t.Fatal("an unchanged order emitted an event")
	}
}

func TestObservedFillInvalidatesOrderAndStartsNewHoldingValuation(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	orders := e.fullBuy("100", "LIMIT", "900", "", "")
	ch := e.svc.Events.SubscribeFor(e.user.ID, nil, false, true)
	defer e.svc.Events.Unsubscribe(ch)
	e.now = e.now.Add(time.Minute)
	e.quote("850")
	quote, err := e.store.Quote(ctx, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.EvaluateQuote(ctx, e.inst.ID, quote); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-ch:
		if change.Type != "order.updated" || change.Data["orderId"] != orders[0].ID || change.Data["status"] != "FILLED" {
			t.Fatalf("unexpected change: %+v", change)
		}
	default:
		t.Fatal("the quote worker did not publish the fill")
	}
	symbols, err := e.store.PortfolioSymbols(ctx, e.user.ID)
	if err != nil || !symbols[e.inst.ID] {
		t.Fatalf("the first fill did not become a portfolio subscription: %v (%v)", symbols, err)
	}
}

func TestInvalidBracketPriceCannotCreateUnprotectedPosition(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx := context.Background()
	for _, price := range []string{"0", "-1", "abc", "801.5"} {
		in := OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID, Side: "BUY", Product: "CASH",
			Type: "MARKET", Quantity: "100", TakeProfitPrice: "1100", StopLossPrice: price}
		if _, err := e.svc.EstimateOrder(ctx, e.user.ID, in); err == nil {
			t.Fatalf("estimate accepted invalid stop: %q", price)
		}
		if _, _, _, err := e.svc.PlaceFull(ctx, e.user.ID, in, nil); err == nil {
			t.Fatalf("placement accepted invalid stop: %q", price)
		}
	}
	orders, err := e.store.ListOrders(ctx, e.acc.ID, nil, 100)
	if err != nil || len(orders) != 0 {
		t.Fatalf("rejected brackets wrote orders: %v, %v", orders, err)
	}
}
