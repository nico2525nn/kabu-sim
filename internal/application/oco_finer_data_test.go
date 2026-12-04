package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// Observations seconds apart fall inside a single one-minute bar; that bar
// must still decide which OCO leg was reached first.
func TestOCOFinerDataUsesBarContainingCloseObservations(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"symbol":"7203.T","interval":"1m","range":"5d","bars":[{"t":"2026-11-30T01:00:00Z","o":"1000","h":"1011","l":"1000","c":"1011","v":"1"}],"errors":[]}`))
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	base := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	tp := storage.Order{InstrumentID: e.inst.ID, Side: trading.Sell, LimitPrice: decimal.NewFromInt(1010)}
	sl := storage.Order{InstrumentID: e.inst.ID, Side: trading.Sell, StopPrice: decimal.NewFromInt(990)}
	q := storage.Quote{InstrumentID: e.inst.ID, Price: decimal.NewFromInt(1011), Currency: money.JPY, MarketTime: base.Add(25 * time.Second)}
	leg, why := e.svc.resolveOCOWithFinerData(context.Background(), tp, sl, base.Add(20*time.Second), q)
	if leg != "TP" {
		t.Fatalf("leg=%q why=%s", leg, why)
	}
}
