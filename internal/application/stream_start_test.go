package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/domain/rules"
)

func TestStartQuoteStreamAutoUsesRuntimeCapability(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, placed, _, err := e.svc.PlaceFull(ctx, e.user.ID, OrderInput{AccountID: e.acc.ID, InstrumentID: e.inst.ID,
		Side: "BUY", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "900", Quantity: "100", TIF: "GTC", SettlementCurrency: "JPY"}, nil)
	if err != nil || len(placed) != 1 {
		t.Fatalf("order %v %+v", err, placed)
	}
	orders := placed
	streamCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "capability": map[string]any{
				"streamAvailable": true, "quoteStream": false, "streamNote": "available; no delivery yet",
			}})
		case "/internal/stream":
			streamCalls++
			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte(`{"type":"subscribed","symbols":["7203.T"]}` + "\n"))
			if flusher != nil {
				flusher.Flush()
			}
			ms := e.now.UnixMilli()
			payload := fmt.Sprintf(`{"type":"quote","symbol":"7203.T","receivedAt":%q,"data":{"id":"7203.T","price":850,"time":%d,"currency":"JPY"}}`, e.now.Format(time.RFC3339Nano), ms)
			_, _ = w.Write([]byte(payload + "\n"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	e.svc.Collector = marketprovider.New(srv.URL, "")
	defer func() { cancel(); srv.Close() }()
	if !e.svc.StartQuoteStream(ctx, "auto") {
		t.Fatal("auto activation ignored runtime stream capability")
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		o, _ := e.store.Order(context.Background(), orders[0].ID)
		if o.Status == "FILLED" {
			if streamCalls == 0 {
				t.Fatal("stream endpoint was not called")
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("auto-started stream did not drive a fill")
}

func TestStartQuoteStreamAutoStaysOffWhenUnavailable(t *testing.T) {
	e := newEnv(t, rules.Full, "1000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/health" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "capability": map[string]any{"streamAvailable": false, "quoteStream": false}})
			return
		}
		calls++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	e.svc.Collector = marketprovider.New(srv.URL, "")
	if e.svc.StartQuoteStream(ctx, "auto") {
		t.Fatal("auto activation started without a stream capability")
	}
	time.Sleep(100 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("stream endpoint called %d times despite unavailable capability", calls)
	}
}
