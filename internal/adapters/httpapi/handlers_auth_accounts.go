package httpapi

import (
	"net/http"
	"strings"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

const sessionCookie = "kabu_session"
const sessionCookiePath = "/api/v1"

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: sessionCookiePath, Expires: expires, HttpOnly: true,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: sessionCookiePath, Expires: time.Unix(0, 0), MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("reg:"+clientIP(r), 10, 10*time.Minute) {
		writeErr(w, r, storage.Err("RATE_LIMITED", "試行回数が多すぎます。しばらく待ってください。", 429))
		return
	}
	var req struct {
		Email           string `json:"email"`
		Password        string `json:"password"`
		AccountName     string `json:"accountName"`
		Mode            string `json:"mode"`
		InitialFunds    string `json:"initialFunds"`
		InitialCurrency string `json:"initialCurrency"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	mode := rules.Mode(strings.ToUpper(req.Mode))
	if mode == "" {
		mode = rules.Easy
	}
	res, err := s.svc.Register(r.Context(), application.RegisterInput{Email: req.Email, Password: req.Password,
		AccountName: req.AccountName, Mode: mode, InitialFunds: req.InitialFunds, InitialCurrency: money.Currency(strings.ToUpper(req.InitialCurrency))})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	s.setSessionCookie(w, res.Token, res.Session.ExpiresAt)
	writeJSON(w, 201, map[string]any{"user": res.User, "token": res.Token, "session": res.Session, "account": res.Account})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("login:"+clientIP(r), 15, 5*time.Minute) {
		writeErr(w, r, storage.Err("RATE_LIMITED", "試行回数が多すぎます。しばらく待ってください。", 429))
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	res, err := s.svc.Login(r.Context(), req.Email, req.Password, r.UserAgent(), clientIP(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	s.setSessionCookie(w, res.Token, res.Session.ExpiresAt)
	writeJSON(w, 200, map[string]any{"user": res.User, "token": res.Token, "session": res.Session})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.svc.Logout(r.Context(), info.Session.ID); err != nil {
		// The session is still valid; do not report it as ended.
		writeErr(w, r, err)
		return
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	settings, err := s.svc.Settings(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"user": info.User, "session": info.Session, "settings": settings})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	sessions, err := s.store.ListSessions(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"sessions": sessions, "currentSessionId": info.Session.ID})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.store.RevokeSession(r.Context(), info.User.ID, r.PathValue("id")); err != nil {
		writeErr(w, r, storage.NotFoundAs(err, storage.Err("SESSION_NOT_FOUND", "端末が見つかりません", 404)))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	if err := s.svc.ChangePassword(r.Context(), info.User.ID, info.Session.ID, req.CurrentPassword, req.NewPassword); err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "note": "other sessions were revoked"})
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.Accounts(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handlePortfolioAnalytics(w http.ResponseWriter, r *http.Request) {
	out, err := s.svc.PortfolioAnalytics(r.Context(), authFrom(r).User.ID, r.URL.Query().Get("range"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, out)
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Name         string `json:"name"`
		Mode         string `json:"mode"`
		InitialFunds string `json:"initialFunds"`
		Currency     string `json:"currency"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	mode := rules.Mode(strings.ToUpper(req.Mode))
	if mode == "" {
		mode = rules.Easy
	}
	ccy := money.Currency(strings.ToUpper(req.Currency))
	if ccy == "" {
		ccy = money.JPY
	}
	amount := "2000000"
	if strings.TrimSpace(req.InitialFunds) != "" {
		amount = req.InitialFunds
	}
	m, err := money.Parse(amount, ccy)
	if err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "初期資金は0以上の半角数字で入力してください", 400))
		return
	}
	var acc storage.Account
	if meta, ok := idemFrom(r); ok {
		acc, err = s.svc.CreateAccountWithKey(r.Context(), info.User.ID, req.Name, mode, m, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	} else {
		acc, err = s.svc.CreateAccount(r.Context(), info.User.ID, req.Name, mode, m)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	s.svc.PublishUser(info.User.ID, "account.created", map[string]any{"accountId": acc.ID})
	writeJSON(w, 201, map[string]any{"account": acc})
}

func (s *Server) handleAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.AccountDetail(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handlePatchAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Name string `json:"name"`
		Mode string `json:"mode"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		if err := s.store.RenameAccount(r.Context(), info.User.ID, r.PathValue("id"), strings.TrimSpace(req.Name)); err != nil {
			writeErr(w, r, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)))
			return
		}
	}
	if strings.TrimSpace(req.Mode) != "" {
		if _, err := s.svc.ChangeMode(r.Context(), info.User.ID, r.PathValue("id"), rules.Mode(strings.ToUpper(req.Mode))); err != nil {
			writeErr(w, r, err)
			return
		}
	}
	out, err := s.svc.AccountDetail(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleDeposit(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	ccy := money.Currency(strings.ToUpper(req.Currency))
	if !ccy.Valid() {
		ccy = money.JPY
	}
	amount, err := money.Parse(req.Amount, ccy)
	if err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "金額は半角数字で入力してください", 400))
		return
	}
	var out application.AccountSummary
	if meta, ok := idemFrom(r); ok {
		out, err = s.svc.DepositWithKey(r.Context(), info.User.ID, r.PathValue("id"), amount, meta.Key, meta.Hash, meta.Method, meta.Path)
	} else {
		out, err = s.svc.Deposit(r.Context(), info.User.ID, r.PathValue("id"), amount)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"account": out})
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if _, err := s.store.AccountOwned(r.Context(), info.User.ID, r.PathValue("id")); err != nil {
		writeErr(w, r, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)))
		return
	}
	limit := atoiDefault(r.URL.Query().Get("limit"), 100)
	rows, err := s.store.Ledger(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entries": rows})
}

func (s *Server) handleChartPrefsGet(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	prefs, err := s.svc.ChartPrefs(r.Context(), info.User.ID, r.PathValue("id"), r.PathValue("iid"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, prefs)
}

func (s *Server) handleChartPrefsPut(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var prefs map[string]any
	if !decodeJSON(w, r, &prefs) {
		return
	}
	out, err := s.svc.SaveChartPrefs(r.Context(), info.User.ID, r.PathValue("id"), r.PathValue("iid"), prefs)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleSellRemainderEstimate(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.EstimateSellRemainder(r.Context(), info.User.ID, r.PathValue("id"), r.PathValue("iid"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleSellRemainder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Memo            string `json:"memo"`
		Quantity        string `json:"quantity"`
		Price           string `json:"price"`
		ExpectedVersion int    `json:"expectedVersion"`
	}
	if r.ContentLength == 0 {
		writeErr(w, r, storage.Err("VALIDATION", "confirmed remainder snapshot is required", 400))
		return
	}
	if !decodeJSONStrict(w, r, &req) {
		return
	}
	if req.Quantity == "" || req.Price == "" || req.ExpectedVersion <= 0 {
		writeErr(w, r, storage.Err("VALIDATION", "quantity, price and expectedVersion are required", 400))
		return
	}
	meta, _ := idemFrom(r)
	o, f, err := s.svc.SellRemainderWithKey(r.Context(), info.User.ID, r.PathValue("id"), r.PathValue("iid"), req.Memo,
		req.Quantity, req.Price, req.ExpectedVersion, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"order": o, "fill": f})
}
