package application

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
)

func fxFrame(price float64, t time.Time) marketprovider.StreamFrame {
	return marketprovider.StreamFrame{Type: "quote", Symbol: "USDJPY=X", ReceivedAt: t.Format(time.RFC3339Nano),
		Data: map[string]any{"id": "USDJPY=X", "price": price, "time": t.UnixMilli()}}
}

func TestFXStreamUsesSourceOrderingAndBootstrapState(t *testing.T) {
	e := newEnv(t, "EASY", "1000")
	ctx := context.Background()
	now := e.now
	if err := e.svc.applyStreamFrame(ctx, fxFrame(150, now)); err != nil {
		t.Fatal(err)
	}
	rate, _, err := e.store.LatestFX(ctx)
	if err != nil || !rate.Equal(decimal.NewFromInt(150)) {
		t.Fatalf("initial FX %s %v", rate, err)
	}
	q, _ := e.store.Quote(ctx, "FX:USDJPY")
	if q.MarketState != "OPEN" || q.PriceBasis != "TRADED" {
		t.Fatalf("FX bootstrap state=%q basis=%q", q.MarketState, q.PriceBasis)
	}
	// Older event must not overwrite.
	if err := e.svc.applyStreamFrame(ctx, fxFrame(140, now.Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
	if rate, _, _ := e.store.LatestFX(ctx); !rate.Equal(decimal.NewFromInt(150)) {
		t.Fatalf("out-of-order FX overwrote latest: %s", rate)
	}
	// Future timestamp is rejected before it can poison valuation.
	if err := e.svc.applyStreamFrame(ctx, fxFrame(999, now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if rate, _, _ := e.store.LatestFX(ctx); !rate.Equal(decimal.NewFromInt(150)) {
		t.Fatalf("future FX overwrote latest: %s", rate)
	}
	// Newer event applies.
	if err := e.svc.applyStreamFrame(ctx, fxFrame(160, now.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	if rate, _, _ := e.store.LatestFX(ctx); !rate.Equal(decimal.NewFromInt(160)) {
		t.Fatalf("newer FX not applied: %s", rate)
	}
}
