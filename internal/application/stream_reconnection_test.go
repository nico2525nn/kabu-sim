package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/domain/rules"
)

func quoteFrame(t *testing.T, e *testEnv, price string) string {
	t.Helper()
	return fmt.Sprintf(`{"type":"quote","symbol":"7203.T","receivedAt":%q,"data":{"id":"7203.T","price":%s,"time":%d,"currency":"JPY"}}`,
		e.now.Format(time.RFC3339Nano), price, e.now.UnixMilli())
}

func TestStreamReconnectSameSetFillsSecondOrder(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var placed []string
	for _, limit := range []string{"900", "800"} {
		_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
			Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: limit, Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
		if err != nil || len(orders) != 1 {
			t.Fatalf("order %s: %v %+v", limit, err, orders)
		}
		placed = append(placed, orders[0].ID)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"type":"subscribed","symbols":["7203.T"]}` + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		price := "850"
		if n > 1 {
			price = "750"
		}
		_, _ = w.Write([]byte(quoteFrame(t, e, price) + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	e.svc.Collector = marketprovider.New(srv.URL, "")
	defer func() { cancel(); srv.Close() }()
	go e.svc.RunQuoteStream(ctx)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		all := true
		for _, id := range placed {
			o, _ := e.store.Order(context.Background(), id)
			if o.Status != "FILLED" {
				all = false
			}
		}
		if all {
			if calls.Load() < 2 {
				t.Fatalf("both orders filled without a reconnect: calls=%d", calls.Load())
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("same-set reconnect did not fill both orders; calls=%d", calls.Load())
}

func TestStartQuoteStreamRetriesUntilCollectorAppears(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, orders, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(orders) != 1 {
		t.Fatalf("order %v %+v", err, orders)
	}
	var ready atomic.Bool
	var streamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/health":
			if !ready.Load() {
				http.Error(w, "starting", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "capability": map[string]any{"streamAvailable": true, "quoteStream": false}})
		case "/internal/stream":
			streamCalls.Add(1)
			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte(`{"type":"subscribed","symbols":["7203.T"]}` + "\n"))
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write([]byte(quoteFrame(t, e, "850") + "\n"))
			if flusher != nil {
				flusher.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	e.svc.Collector = marketprovider.New(srv.URL, "")
	defer func() { cancel(); srv.Close() }()
	if e.svc.StartQuoteStream(ctx, "auto") {
		t.Fatal("stream should not report active before collector health is available")
	}
	time.Sleep(250 * time.Millisecond)
	if streamCalls.Load() != 0 {
		t.Fatal("stream attempted before health became available")
	}
	ready.Store(true)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		o, _ := e.store.Order(context.Background(), orders[0].ID)
		if o.Status == "FILLED" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("supervisor did not activate the stream after the collector appeared")
}
