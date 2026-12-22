package httpapi

import (
	"net/http"
	"strings"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, 200, map[string]any{"results": []any{}})
		return
	}
	market := rules.Market(strings.ToUpper(r.URL.Query().Get("market")))
	results, warning, err := s.svc.Search(r.Context(), info.User.ID, q, market)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ids := []string{}
	for _, in := range results {
		ids = append(ids, in.ID)
	}
	qs, err := s.store.Quotes(r.Context(), ids)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, in := range results {
		row := map[string]any{"instrument": in}
		if q, ok := qs[in.ID]; ok {
			row["quote"] = q
		}
		out = append(out, row)
	}
	resp := map[string]any{"results": out}
	if warning != "" {
		resp["warning"] = warning
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handleInstrument(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.InstrumentDetail(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleQuote(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.Instrument(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, r, storage.NotFoundAs(err, storage.Err("INSTRUMENT_NOT_FOUND", "銘柄が見つかりません", 404)))
		return
	}
	q, err := s.store.Quote(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, storage.Err("QUOTE_UNAVAILABLE", "価格を取得できません", 503))
		return
	}
	writeJSON(w, 200, map[string]any{"quote": q})
}

func (s *Server) handleRefreshQuote(w http.ResponseWriter, r *http.Request) {
	q, err := s.svc.RefreshQuote(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"quote": q})
}

func (s *Server) handleBars(w http.ResponseWriter, r *http.Request) {
	adjusted := r.URL.Query().Get("adjusted") == "true"
	out, err := s.svc.Bars(r.Context(), r.PathValue("id"), r.URL.Query().Get("interval"), r.URL.Query().Get("range"), adjusted)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleCompany(w http.ResponseWriter, r *http.Request) {
	out, err := s.svc.Company(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	out, err := s.svc.InstrumentEvents(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleRankings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	market := rules.Market(strings.ToUpper(q.Get("market")))
	if market == "" {
		market = rules.US
	}
	limits := map[string]decimal.Decimal{}
	for _, name := range []string{"minPrice", "maxPrice", "minChange", "maxChange", "minVolume"} {
		d, err := money.ParseNumber(q.Get(name))
		if err != nil {
			writeErr(w, r, storage.Err("VALIDATION", "絞り込みの条件は半角数字で入力してください", 400))
			return
		}
		limits[name] = d
	}
	out, err := s.svc.Rankings(r.Context(), market, q.Get("preset"), q.Get("sort"), limits["minPrice"], limits["maxPrice"],
		limits["minChange"], limits["maxChange"], limits["minVolume"], q.Get("sector"), atoiDefault(q.Get("limit"), 50))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleLatency(w http.ResponseWriter, r *http.Request) {
	points, err := s.store.RecentLatency(r.Context(), atoiDefault(r.URL.Query().Get("limit"), 100))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"points": points, "note": "providerLagMs and internalLagMs are separate measurements; provider delay is not hidden."})
}

func (s *Server) handleWatchlist(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.svc.Watchlist(r.Context(), info.User.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (s *Server) handleWatchAdd(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		InstrumentID string `json:"instrumentId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.svc.AddWatch(r.Context(), info.User.ID, req.InstrumentID); err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"ok": true})
}

func (s *Server) handleWatchRemove(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.svc.RemoveWatch(r.Context(), info.User.ID, r.PathValue("id")); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
