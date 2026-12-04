package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
)

func (s *Server) handleTransferPreview(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in storage.TransferInput
	if !decodeJSON(w, r, &in) {
		return
	}
	in.UserID = info.User.ID
	out, err := s.svc.PreviewTransfer(r.Context(), info.User.ID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in storage.TransferInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var res storage.TransferResult
	var err error
	if meta, ok := idemFrom(r); ok {
		res, err = s.svc.TransferWithKey(r.Context(), info.User.ID, in, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	} else {
		res, err = s.svc.Transfer(r.Context(), info.User.ID, in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, res)
}

func (s *Server) handleTransfers(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.Transfers(r.Context(), info.User.ID, atoiDefault(r.URL.Query().Get("limit"), 50))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"transfers": out})
}

func (s *Server) handleConversionQuote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FromCurrency string `json:"fromCurrency"`
		ToCurrency   string `json:"toCurrency"`
		Amount       string `json:"amount"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	amt, err := decimal.NewFromString(req.Amount)
	if err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "金額は半角数字で入力してください", 400))
		return
	}
	q, err := s.svc.ConvertQuote(r.Context(), money.Currency(strings.ToUpper(req.FromCurrency)), money.Currency(strings.ToUpper(req.ToCurrency)), amt)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, q)
}

func (s *Server) handleConvert(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		AccountID    string `json:"accountId"`
		FromCurrency string `json:"fromCurrency"`
		ToCurrency   string `json:"toCurrency"`
		Amount       string `json:"amount"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	amt, err := decimal.NewFromString(req.Amount)
	if err != nil {
		writeErr(w, r, storage.Err("VALIDATION", "金額は半角数字で入力してください", 400))
		return
	}
	var q application.ConversionQuote
	if meta, ok := idemFrom(r); ok {
		q, err = s.svc.ConvertWithKey(r.Context(), info.User.ID, req.AccountID, money.Currency(strings.ToUpper(req.FromCurrency)), money.Currency(strings.ToUpper(req.ToCurrency)), amt, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	} else {
		q, err = s.svc.Convert(r.Context(), info.User.ID, req.AccountID, money.Currency(strings.ToUpper(req.FromCurrency)), money.Currency(strings.ToUpper(req.ToCurrency)), amt)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, q)
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.Alerts(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"alerts": out})
}

func (s *Server) handleCreateAlert(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		InstrumentID string `json:"instrumentId"`
		Condition    string `json:"condition"`
		Price        string `json:"price"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	out, err := s.svc.CreateAlert(r.Context(), info.User.ID, req.InstrumentID, strings.ToUpper(req.Condition), req.Price)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, out)
}

func (s *Server) handleDeleteAlert(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.svc.DeleteAlert(r.Context(), info.User.ID, r.PathValue("id")); err != nil {
		writeErr(w, r, storage.Err("ALERT_NOT_FOUND", "アラートが見つかりません", 404))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	q := r.URL.Query()
	limit := atoiDefault(q.Get("limit"), 100)
	var before time.Time
	if raw := q.Get("before"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			writeErr(w, r, storage.Err("VALIDATION", "before must be RFC3339", 400))
			return
		}
		before = t
	}
	out, err := s.svc.NotificationsPage(r.Context(), info.User.ID, before, q.Get("beforeId"), limit, q.Get("unread") == "true")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	nextBefore, nextID := "", ""
	if len(out) == limit && limit > 0 {
		last := out[len(out)-1]
		nextBefore, nextID = last.CreatedAt.Format(time.RFC3339Nano), last.ID
	}
	writeJSON(w, 200, map[string]any{"notifications": out, "nextBefore": nextBefore, "nextBeforeId": nextID})
}

func (s *Server) handleReadNotifications(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		IDs []string `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.svc.MarkNotificationsRead(r.Context(), info.User.ID, req.IDs); err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.Settings(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req storage.SettingsPatch
	if !decodeJSON(w, r, &req) {
		return
	}
	out, err := s.svc.UpdateSettings(r.Context(), info.User.ID, req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleJournal(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	query := r.URL.Query()
	out, err := s.svc.Journal(r.Context(), info.User.ID, query.Get("accountId"), query.Get("orderId"), query.Get("instrumentId"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"notes": out})
}

func (s *Server) handleAddJournal(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		AccountID    string `json:"accountId"`
		InstrumentID string `json:"instrumentId"`
		OrderID      string `json:"orderId"`
		Body         string `json:"body"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	out, err := s.svc.AddJournal(r.Context(), info.User.ID, req.AccountID, req.InstrumentID, req.OrderID, req.Body)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, out)
}

// SSE is a delivery path only; notification/order state remains authoritative
// in the REST endpoints and database.
func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, r, storage.Err("STREAM_UNSUPPORTED", "streaming unavailable", 500))
		return
	}
	mode := r.URL.Query().Get("mode")
	var symbols map[string]bool
	switch mode {
	case "", "portfolio":
	case "quote":
		id := r.URL.Query().Get("instrument")
		if id == "" || len(id) > 128 {
			writeErr(w, r, storage.Err("VALIDATION", "instrument is required for quote mode", 400))
			return
		}
		symbols = map[string]bool{id: true}
	default:
		writeErr(w, r, storage.Err("VALIDATION", "unknown event stream mode", 400))
		return
	}
	ch := s.svc.Events.SubscribeFor(info.User.ID, symbols, mode == "", mode != "quote")
	defer s.svc.Events.Unsubscribe(ch)
	if mode == "portfolio" {
		symbols, err := s.store.PortfolioSymbols(r.Context(), info.User.ID)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		s.svc.Events.SetQuotes(ch, symbols)
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	_, _ = fmt.Fprintf(w, "event: ready\ndata: {\"ok\":true,\"sessionId\":%q}\n\n", info.Session.ID)
	flusher.Flush()
	lastPrices := map[string]string{}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.UserID != "" {
				// A stream is not a permanent authorization grant. Revalidate
				// private deliveries so logout/password rotation/session revoke
				// stops account data immediately.
				if _, _, err := s.svc.Authenticate(r.Context(), info.Token); err != nil {
					return
				}
			}
			if mode == "portfolio" {
				if ev.Type == "quote" {
					id, _ := ev.Data["instrumentId"].(string)
					price, _ := ev.Data["price"].(string)
					if price == "" || lastPrices[id] == price {
						continue
					}
					lastPrices[id] = price
					_, _ = fmt.Fprint(w, "event: valuation\ndata: {\"type\":\"valuation\",\"data\":{}}\n\n")
					flusher.Flush()
					continue
				}
				refreshSymbols := ev.Type == "account.updated" || ev.Type == "account.created" ||
					ev.Type == "transfer" || ev.Type == "margin.liquidated" ||
					(ev.Type == "order.updated" && ev.Data["status"] == "FILLED")
				if refreshSymbols {
					next, err := s.store.PortfolioSymbols(r.Context(), info.User.ID)
					if err != nil {
						return
					}
					s.svc.Events.SetQuotes(ch, next)
					for id := range lastPrices {
						if !next[id] {
							delete(lastPrices, id)
						}
					}
				}
			}
			b, _ := json.Marshal(map[string]any{"type": ev.Type, "data": ev.Data, "at": ev.At.Format(time.RFC3339Nano)})
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
			flusher.Flush()
		case <-ticker.C:
			if _, _, err := s.svc.Authenticate(r.Context(), info.Token); err != nil {
				return
			}
			if mode == "" {
				_, _ = fmt.Fprintf(w, ": keepalive %s\n\n", time.Now().UTC().Format(time.RFC3339))
			} else {
				_, _ = fmt.Fprint(w, ":\n\n")
			}
			flusher.Flush()
		}
	}
}
