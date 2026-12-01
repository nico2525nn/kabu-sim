package marketprovider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamConsumesManagedNDJSON(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/internal/stream" || r.URL.Query().Get("symbols") != "AAPL" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"subscribed","symbols":["AAPL"]}`)
		fmt.Fprintln(w, `{"type":"quote","symbol":"AAPL","data":{"id":"AAPL","price":100},"receivedAt":"2026-11-30T01:00:00Z"}`)
		fmt.Fprintln(w, `{"type":"heartbeat"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "secret")
	err := c.Stream(context.Background(), []string{"AAPL"}, func(f StreamFrame) { got = append(got, f.Type) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "subscribed,quote,heartbeat" {
		t.Fatalf("frames %v", got)
	}
}

func TestStreamRejectsUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad token", http.StatusUnauthorized)
	}))
	defer srv.Close()
	err := New(srv.URL, "wrong").Stream(context.Background(), []string{"AAPL"}, func(StreamFrame) {})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected auth error, got %v", err)
	}
}
