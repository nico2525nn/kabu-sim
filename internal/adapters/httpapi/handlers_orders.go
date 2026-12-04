package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

func decodeOrderInput(w http.ResponseWriter, r *http.Request) (application.OrderInput, bool) {
	var in application.OrderInput
	if !decodeJSON(w, r, &in) {
		return in, false
	}
	return in, true
}

func (s *Server) handleEstimate(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	in, ok := decodeOrderInput(w, r)
	if !ok {
		return
	}
	out, err := s.svc.EstimateOrder(r.Context(), info.User.ID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleEasyOrder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	in, ok := decodeOrderInput(w, r)
	if !ok {
		return
	}
	var estimate application.OrderEstimate
	var order storage.Order
	var fill storage.Fill
	var err error
	if meta, ok := idemFrom(r); ok {
		estimate, order, fill, err = s.svc.PlaceEasyWithKey(r.Context(), info.User.ID, in, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	} else {
		estimate, order, fill, err = s.svc.PlaceEasy(r.Context(), info.User.ID, in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"estimate": estimate, "order": order, "fill": fill})
}

func (s *Server) handlePlaceOrder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	in, ok := decodeOrderInput(w, r)
	if !ok {
		return
	}
	var estimate application.OrderEstimate
	var orders []storage.Order
	var fills []storage.Fill
	var err error
	if meta, ok := idemFrom(r); ok {
		estimate, orders, fills, err = s.svc.PlaceFullWithKey(r.Context(), info.User.ID, in, application.IdemMeta{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	} else {
		estimate, orders, fills, err = s.svc.PlaceFull(r.Context(), info.User.ID, in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"estimate": estimate, "orders": orders, "fills": fills})
}

func (s *Server) handleOrders(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	accountID := r.URL.Query().Get("accountId")
	if accountID == "" {
		writeErr(w, r, storage.Err("VALIDATION", "accountId is required", 400))
		return
	}
	statuses := []string{}
	if st := strings.TrimSpace(r.URL.Query().Get("status")); st != "" {
		for _, x := range strings.Split(st, ",") {
			if x = strings.ToUpper(strings.TrimSpace(x)); x != "" {
				statuses = append(statuses, x)
			}
		}
	}
	limit := 200
	if value := r.URL.Query().Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeErr(w, r, storage.Err("VALIDATION", "limit must be between 1 and 200", 400))
			return
		}
		limit = n
	}
	orders, next, err := s.svc.Orders(r.Context(), info.User.ID, accountID, statuses, limit, r.URL.Query().Get("beforeId"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"orders": orders, "nextCursor": next})
}

func (s *Server) handleOrder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	o, fills, err := s.svc.Order(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"order": o, "fills": fills})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	o, err := s.svc.CancelOrder(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"order": o})
}
