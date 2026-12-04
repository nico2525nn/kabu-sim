package httpapi

import (
	"compress/gzip"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// Compress cacheable web assets and buffered JSON reads while leaving SSE,
// range requests and writes on their original response path.
func compressReads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Path == "/api/v1/events" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		out := &compressedRead{ResponseWriter: w}
		defer func() {
			if out.gzip != nil {
				_ = out.gzip.Close()
			}
		}()
		next.ServeHTTP(out, r)
	})
}

func acceptsGzip(header string) bool {
	for _, encoding := range strings.Split(header, ",") {
		name, params, err := mime.ParseMediaType(encoding)
		if err == nil && strings.EqualFold(name, "gzip") {
			if q := params["q"]; q != "" {
				n, err := strconv.ParseFloat(q, 64)
				return err == nil && n > 0 && n <= 1
			}
			return true
		}
	}
	return false
}

type compressedRead struct {
	http.ResponseWriter
	gzip  *gzip.Writer
	wrote bool
}

func (w *compressedRead) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	h := w.Header()
	contentType, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	switch contentType {
	case "application/json", "text/html", "text/css", "text/javascript", "application/javascript", "image/svg+xml":
		if status == http.StatusOK && h.Get("Content-Encoding") == "" {
			w.gzip, _ = gzip.NewWriterLevel(w.ResponseWriter, gzip.BestSpeed)
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
				h.Set("ETag", "W/"+etag)
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *compressedRead) Write(body []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.gzip != nil {
		return w.gzip.Write(body)
	}
	return w.ResponseWriter.Write(body)
}
