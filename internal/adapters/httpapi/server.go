package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

type Config struct {
	WebDir        string
	CookieSecure  bool
	AllowedOrigin string
	Version       string
}

type Server struct {
	svc     *application.Service
	store   *storage.Store
	cfg     Config
	mux     *http.ServeMux
	logger  *slog.Logger
	limiter *rateLimiter
	idem    *idemLocks
}

func New(svc *application.Service, cfg Config, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stdout, nil))
	}
	s := &Server{svc: svc, store: svc.Store, cfg: cfg, mux: http.NewServeMux(), logger: logger, limiter: newRateLimiter(), idem: newIdemLocks()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.middleware(compressReads(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authed(s.handleLogout))
	s.mux.HandleFunc("GET /api/v1/auth/me", s.authed(s.handleMe))
	s.mux.HandleFunc("GET /api/v1/auth/sessions", s.authed(s.handleSessions))
	s.mux.HandleFunc("DELETE /api/v1/auth/sessions/{id}", s.authed(s.handleRevokeSession))
	s.mux.HandleFunc("POST /api/v1/auth/password", s.authed(s.handlePassword))

	s.mux.HandleFunc("GET /api/v1/accounts", s.authed(s.handleAccounts))
	s.mux.HandleFunc("GET /api/v1/portfolio/analytics", s.authed(s.handlePortfolioAnalytics))
	// The key is optional here: apps up to 0.2.6 do not send one.
	s.mux.HandleFunc("POST /api/v1/accounts", s.authed(s.idempotent(false, s.handleCreateAccount)))
	s.mux.HandleFunc("GET /api/v1/accounts/{id}", s.authed(s.handleAccount))
	s.mux.HandleFunc("PATCH /api/v1/accounts/{id}", s.authed(s.handlePatchAccount))
	s.mux.HandleFunc("POST /api/v1/accounts/{id}/deposits", s.authed(s.idempotent(true, s.handleDeposit)))
	s.mux.HandleFunc("GET /api/v1/accounts/{id}/ledger", s.authed(s.handleLedger))
	s.mux.HandleFunc("PUT /api/v1/accounts/{id}/instruments/{iid}/chart-prefs", s.authed(s.handleChartPrefsPut))
	s.mux.HandleFunc("GET /api/v1/accounts/{id}/instruments/{iid}/chart-prefs", s.authed(s.handleChartPrefsGet))
	s.mux.HandleFunc("POST /api/v1/accounts/{id}/holdings/{iid}/sell-remainder", s.authed(s.idempotent(true, s.handleSellRemainder)))
	s.mux.HandleFunc("GET /api/v1/accounts/{id}/holdings/{iid}/sell-remainder/estimate", s.authed(s.handleSellRemainderEstimate))

	s.mux.HandleFunc("GET /api/v1/instruments/search", s.authed(s.handleSearch))
	s.mux.HandleFunc("GET /api/v1/instruments/{id}", s.authed(s.handleInstrument))
	s.mux.HandleFunc("GET /api/v1/instruments/{id}/quote", s.authed(s.handleQuote))
	s.mux.HandleFunc("POST /api/v1/instruments/{id}/refresh", s.authed(s.handleRefreshQuote))
	s.mux.HandleFunc("GET /api/v1/instruments/{id}/bars", s.authed(s.handleBars))
	s.mux.HandleFunc("GET /api/v1/instruments/{id}/company", s.authed(s.handleCompany))
	s.mux.HandleFunc("GET /api/v1/instruments/{id}/events", s.authed(s.handleEvents))
	s.mux.HandleFunc("GET /api/v1/markets/rankings", s.authed(s.handleRankings))
	s.mux.HandleFunc("GET /api/v1/market/latency", s.authed(s.handleLatency))
	s.mux.HandleFunc("GET /api/v1/watchlist", s.authed(s.handleWatchlist))
	s.mux.HandleFunc("POST /api/v1/watchlist", s.authed(s.handleWatchAdd))
	s.mux.HandleFunc("DELETE /api/v1/watchlist/{id}", s.authed(s.handleWatchRemove))

	s.mux.HandleFunc("POST /api/v1/orders/estimate", s.authed(s.handleEstimate))
	s.mux.HandleFunc("POST /api/v1/orders/easy", s.authed(s.idempotent(true, s.handleEasyOrder)))
	s.mux.HandleFunc("POST /api/v1/orders", s.authed(s.idempotent(true, s.handlePlaceOrder)))
	s.mux.HandleFunc("GET /api/v1/orders", s.authed(s.handleOrders))
	s.mux.HandleFunc("GET /api/v1/orders/{id}", s.authed(s.handleOrder))
	s.mux.HandleFunc("POST /api/v1/orders/{id}/cancel", s.authed(s.handleCancel))

	s.mux.HandleFunc("POST /api/v1/transfers/preview", s.authed(s.handleTransferPreview))
	s.mux.HandleFunc("POST /api/v1/transfers", s.authed(s.idempotent(true, s.handleTransfer)))
	s.mux.HandleFunc("GET /api/v1/transfers", s.authed(s.handleTransfers))
	s.mux.HandleFunc("POST /api/v1/conversions/quote", s.authed(s.handleConversionQuote))
	s.mux.HandleFunc("POST /api/v1/conversions", s.authed(s.idempotent(true, s.handleConvert)))

	s.mux.HandleFunc("GET /api/v1/alerts", s.authed(s.handleAlerts))
	s.mux.HandleFunc("POST /api/v1/alerts", s.authed(s.idempotent(false, s.handleCreateAlert)))
	s.mux.HandleFunc("DELETE /api/v1/alerts/{id}", s.authed(s.handleDeleteAlert))
	s.mux.HandleFunc("GET /api/v1/notifications", s.authed(s.handleNotifications))
	s.mux.HandleFunc("POST /api/v1/notifications/read", s.authed(s.handleReadNotifications))
	s.mux.HandleFunc("GET /api/v1/settings", s.authed(s.handleSettings))
	s.mux.HandleFunc("PATCH /api/v1/settings", s.authed(s.handlePatchSettings))
	s.mux.HandleFunc("GET /api/v1/journal", s.authed(s.handleJournal))
	s.mux.HandleFunc("POST /api/v1/journal", s.authed(s.handleAddJournal))
	s.mux.HandleFunc("GET /api/v1/events", s.authed(s.handleEventsStream))

	s.mux.HandleFunc("/", s.handleStatic)
}

type ctxKey string

const (
	ctxUser       ctxKey = "user"
	ctxSession    ctxKey = "session"
	ctxAuth       ctxKey = "auth"
	ctxReqID      ctxKey = "requestID"
	ctxIdemKey    ctxKey = "idempotencyKey"
	ctxIdemHash   ctxKey = "idempotencyHash"
	ctxIdemMethod ctxKey = "idempotencyMethod"
	ctxIdemPath   ctxKey = "idempotencyPath"
)

type authInfo struct {
	User       storage.User
	Session    storage.Session
	Token      string
	FromCookie bool
	IsBearer   bool
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := randomID("req")
		ctx := context.WithValue(r.Context(), ctxReqID, reqID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		if isUnsafe(r.Method) {
			if origin := r.Header.Get("Origin"); origin != "" && !s.originAllowed(origin, r.Host) {
				writeErr(w, r, storage.Err("ORIGIN_DENIED", "origin not allowed", 403))
				return
			}
		}
		if s.cfg.AllowedOrigin != "" {
			origin := r.Header.Get("Origin")
			if origin == s.cfg.AllowedOrigin {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PATCH,DELETE,OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization,Idempotency-Key,X-Requested-With")
				w.Header().Set("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		defer func() {
			if p := recover(); p != nil {
				s.logger.Error("panic", "error", p, "requestId", reqID)
				writeErr(w, r, storage.Err("INTERNAL", "internal error", 500))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, err := s.auth(r)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), ctxAuth, info)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) auth(r *http.Request) (authInfo, error) {
	token := ""
	fromCookie := false
	isBearer := false
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(ah, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(ah, "Bearer "))
		isBearer = true
	}
	if token == "" {
		if c, err := r.Cookie(sessionCookie); err == nil {
			token = c.Value
			fromCookie = true
		}
	}
	if token == "" {
		return authInfo{}, storage.Err("UNAUTHENTICATED", "ログインしてください", 401)
	}
	if fromCookie && isUnsafe(r.Method) {
		if r.Header.Get("X-Requested-With") != "kabu-sim" {
			return authInfo{}, storage.Err("CSRF_REQUIRED", "missing X-Requested-With", 403)
		}
		if origin := r.Header.Get("Origin"); origin != "" && !s.originAllowed(origin, r.Host) {
			return authInfo{}, storage.Err("ORIGIN_DENIED", "origin not allowed", 403)
		}
	}
	u, sess, err := s.svc.Authenticate(r.Context(), token)
	if err != nil {
		return authInfo{}, err
	}
	return authInfo{User: u, Session: sess, Token: token, FromCookie: fromCookie, IsBearer: isBearer}, nil
}

func isUnsafe(method string) bool {
	return method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut || method == http.MethodDelete
}

func (s *Server) originAllowed(origin, host string) bool {
	if s.cfg.AllowedOrigin != "" && origin == s.cfg.AllowedOrigin {
		return true
	}
	// Same-origin requests; TLS terminators are reflected by the browser
	// origin, so compare host only.
	u, err := http.NewRequest(http.MethodGet, origin, nil)
	if err != nil {
		return false
	}
	return u.Host == host
}

func authFrom(r *http.Request) authInfo {
	v, _ := r.Context().Value(ctxAuth).(authInfo)
	return v
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	status := 500
	code := "INTERNAL"
	msg := "internal error"
	retryable := false
	extra := map[string]any(nil)
	var ae *storage.AppError
	if errors.As(err, &ae) {
		status, code, msg, retryable, extra = ae.Status, ae.Code, ae.Message, ae.Retryable, ae.Extra
		if status == 0 {
			status = 500
		}
	} else if errors.Is(err, storage.ErrNotFound) {
		status, code, msg = 404, "NOT_FOUND", "not found"
	} else if errors.Is(err, storage.ErrConflict) {
		status, code, msg = 409, "CONFLICT", "conflict"
	} else if errors.Is(err, context.Canceled) {
		return
	} else {
		// Do not leak SQL or internal details to clients.
		log.Printf("request %s: internal error: %v", r.Context().Value(ctxReqID), err)
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg, "retryable": retryable,
		"requestId": r.Context().Value(ctxReqID), "details": extra}})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	ct := r.Header.Get("Content-Type")
	if ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
			writeErr(w, r, storage.Err("CONTENT_TYPE_REQUIRED", "Content-Type: application/json is required", 415))
			return false
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "リクエストの形式が正しくありません", 400))
		return false
	}
	return true
}

func decodeJSONStrict(w http.ResponseWriter, r *http.Request, dst any) bool {
	ct := r.Header.Get("Content-Type")
	if ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
			writeErr(w, r, storage.Err("CONTENT_TYPE_REQUIRED", "Content-Type: application/json is required", 415))
			return false
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "リクエストの形式が正しくありません", 400))
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeErr(w, r, storage.Err("VALIDATION", "trailing JSON body", 400))
		return false
	}
	return true
}

// ---- idempotency ----

type idemLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func newIdemLocks() *idemLocks { return &idemLocks{m: map[string]*sync.Mutex{}} }

func (l *idemLocks) get(k string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.m[k]
	if m == nil {
		m = &sync.Mutex{}
		l.m[k] = m
	}
	return m
}

type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBuffered() *bufferedResponse            { return &bufferedResponse{header: http.Header{}} }
func (b *bufferedResponse) Header() http.Header { return b.header }
func (b *bufferedResponse) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}
func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = 200
	}
	if b.body.Len() < 4<<20 {
		return b.body.Write(p)
	}
	return len(p), nil
}

func (s *Server) idempotent(required bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info := authFrom(r)
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" {
			if required {
				writeErr(w, r, storage.Err("IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required", 400))
				return
			}
			next(w, r)
			return
		}
		if len(key) > 200 {
			writeErr(w, r, storage.Err("VALIDATION", "Idempotency-Key is too long", 400))
			return
		}
		const maxCommandBody = 2 << 20
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxCommandBody+1))
		if err != nil {
			writeErr(w, r, storage.Err("VALIDATION", "could not read request body", 400))
			return
		}
		if len(raw) > maxCommandBody {
			writeErr(w, r, storage.Err("VALIDATION", "送信内容が大きすぎます", http.StatusRequestEntityTooLarge))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		h := sha256.Sum256(append([]byte(r.Method+"\n"+r.URL.RequestURI()+"\n"), raw...))
		hash := hex.EncodeToString(h[:])
		lock := s.idem.get(info.User.ID + "|" + key)
		lock.Lock()
		defer lock.Unlock()
		rec, ok, err := s.store.Idempotency(r.Context(), info.User.ID, key)
		if err != nil {
			// Unknown is not "new": running the command could repeat it.
			writeErr(w, r, err)
			return
		}
		if ok {
			if rec.RequestHash != hash {
				writeErr(w, r, storage.Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409))
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Idempotent-Replay", "true")
			w.WriteHeader(rec.Status)
			_, _ = w.Write([]byte(rec.ResponseBody))
			return
		}
		ctx := context.WithValue(r.Context(), ctxIdemKey, key)
		ctx = context.WithValue(ctx, ctxIdemHash, hash)
		ctx = context.WithValue(ctx, ctxIdemMethod, r.Method)
		ctx = context.WithValue(ctx, ctxIdemPath, r.URL.RequestURI())
		r = r.WithContext(ctx)
		buf := newBuffered()
		next(buf, r)
		if buf.status == 0 {
			buf.status = 200
		}
		for k, vals := range buf.header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(buf.status)
		_, _ = w.Write(buf.body.Bytes())
		// The service methods for money commands persist the idempotency row in
		// the command's own DB transaction. This fallback is only for optional
		// endpoints that do not implement a durable command record.
		if buf.status >= 200 && buf.status < 300 {
			// Saving keeps an existing row, so a durable record is never replaced.
			if err := s.store.SaveIdempotency(context.WithoutCancel(r.Context()), info.User.ID, key, r.Method, r.URL.RequestURI(), hash, buf.status, buf.body.String()); err != nil {
				log.Printf("request %s: save idempotency record: %v", r.Context().Value(ctxReqID), err)
			}
		}
	}
}

type idemMeta struct {
	Key, Hash, Method, Path string
}

func idemFrom(r *http.Request) (idemMeta, bool) {
	key, _ := r.Context().Value(ctxIdemKey).(string)
	if key == "" {
		return idemMeta{}, false
	}
	hash, _ := r.Context().Value(ctxIdemHash).(string)
	method, _ := r.Context().Value(ctxIdemMethod).(string)
	path, _ := r.Context().Value(ctxIdemPath).(string)
	return idemMeta{Key: key, Hash: hash, Method: method, Path: path}, true
}

// ---- rate limiting ----

type rateLimiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func newRateLimiter() *rateLimiter { return &rateLimiter{m: map[string][]time.Time{}} }

func (l *rateLimiter) allow(key string, max int, window time.Duration) bool {
	now := time.Now()
	cut := now.Add(-window)
	l.mu.Lock()
	defer l.mu.Unlock()
	arr := l.m[key]
	keep := arr[:0]
	for _, t := range arr {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	keep = append(keep, now)
	l.m[key] = keep
	return len(keep) <= max
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := s.store.DB.Ping() == nil
	status := 200
	if !dbOK {
		status = 503
	}
	writeJSON(w, status, map[string]any{"ok": dbOK, "version": s.cfg.Version, "time": time.Now().UTC().Format(time.RFC3339),
		"database": dbOK})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.svc.Capabilities(r.Context()))
}

// ---- static ----

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, r, storage.Err("NOT_FOUND", "not found", 404))
		return
	}
	dir := s.cfg.WebDir
	if dir == "" {
		dir = "clients/web/dist"
	}
	path := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if path == "." {
		path = "index.html"
	}
	base := filepath.Clean(dir)
	full := filepath.Join(base, path)
	rel, err := filepath.Rel(base, full)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		writeErr(w, r, storage.Err("NOT_FOUND", "not found", 404))
		return
	}
	if st, err := os.Stat(full); err == nil && !st.IsDir() {
		if ct := mime.TypeByExtension(filepath.Ext(full)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if strings.HasPrefix(path, "assets/") && viteHashed(filepath.Base(path)) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, full)
		return
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeFile(w, r, index)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write([]byte("kabu-sim API is running. Web client is not built; run the web build.\n"))
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// viteHashed reports whether name follows Vite's "[name]-[hash].ext" output,
// where the hash is exactly 8 base64url characters (and may itself contain '-').
func viteHashed(name string) bool {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if len(stem) < 10 || stem[len(stem)-9] != '-' {
		return false
	}
	for _, c := range stem[len(stem)-8:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
