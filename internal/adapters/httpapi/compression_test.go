package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadCompressionPreservesBodyAndSkipsStream(t *testing.T) {
	body := strings.Repeat(`{"price":"1200","currency":"JPY"}`, 100)
	handler := compressReads(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/events" {
			if _, ok := w.(http.Flusher); !ok {
				t.Fatal("missing SSE flusher")
			}
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		}
		_, _ = io.WriteString(w, body)
	}))
	for _, test := range []struct {
		path, encoding string
		gzip           bool
	}{
		{"/api/v1/accounts", "gzip", true},
		{"/api/v1/accounts", "br, gzip;q=0", false},
		{"/api/v1/events", "gzip", false},
	} {
		req := httptest.NewRequest(http.MethodGet, test.path, nil)
		req.Header.Set("Accept-Encoding", test.encoding)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if got := out.Header().Get("Content-Encoding") == "gzip"; got != test.gzip {
			t.Fatalf("%s %s compressed=%v", test.path, test.encoding, got)
		}
		if test.gzip {
			reader, err := gzip.NewReader(out.Body)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(reader)
			reader.Close()
			if err != nil || string(got) != body {
				t.Fatal("gzip did not preserve the response")
			}
		} else if out.Body.String() != body {
			t.Fatal("identity changed the response")
		}
	}
}
