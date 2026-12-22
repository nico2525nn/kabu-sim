package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type Alert struct {
	ID           string          `json:"id"`
	UserID       string          `json:"-"`
	InstrumentID string          `json:"instrumentId"`
	Symbol       string          `json:"symbol"`
	Condition    string          `json:"condition"`
	Price        decimal.Decimal `json:"-"`
	PriceS       string          `json:"price"`
	Enabled      bool            `json:"enabled"`
	TriggeredAt  *time.Time      `json:"triggeredAt,omitempty"`
	LastPrice    string          `json:"lastPrice,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
}

type Notification struct {
	ID        string         `json:"id"`
	UserID    string         `json:"-"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data"`
	ReadAt    *time.Time     `json:"readAt,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
}

// CreateAlert saves an alert; replayed is true when the command had already run.
func (s *Store) CreateAlert(ctx context.Context, userID, instrumentID, symbol, condition, price string, cmd *IdemCommand) (a Alert, replayed bool, err error) {
	if condition != "ABOVE" && condition != "BELOW" {
		return Alert{}, false, Err("VALIDATION", "アラートの条件を選んでください", 400)
	}
	d, err := money.ParseNumber(price)
	if err != nil || !d.IsPositive() {
		return Alert{}, false, Err("VALIDATION", "アラート価格は0より大きい値にしてください", 400)
	}
	now := s.now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if replayed, err = s.ReplayTx(ctx, tx, userID, cmd, &a); err != nil || replayed {
			return err
		}
		a = Alert{ID: NewID("alr"), UserID: userID, InstrumentID: instrumentID, Symbol: symbol, Condition: condition, Price: d, PriceS: d.String(), Enabled: true, CreatedAt: now}
		if _, err := tx.ExecContext(ctx, `INSERT INTO alerts(id,user_id,instrument_id,symbol,condition,price,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,1,?,?)`,
			a.ID, userID, instrumentID, symbol, condition, d.String(), fmtTime(now), fmtTime(now)); err != nil {
			return err
		}
		return s.SaveReceiptTx(ctx, tx, userID, cmd, 201, a)
	})
	if err != nil {
		return Alert{}, false, err
	}
	return a, replayed, nil
}

func (s *Store) Alerts(ctx context.Context, userID string) ([]Alert, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,instrument_id,symbol,condition,price,enabled,triggered_at,COALESCE(last_price,''),created_at
		FROM alerts WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var last string
		var price decColumn
		var created timeColumn
		var enabled int
		var trig timeColumn
		if err := rows.Scan(&a.ID, &a.UserID, &a.InstrumentID, &a.Symbol, &a.Condition, &price, &enabled, &trig, &last, &created); err != nil {
			return nil, err
		}
		a.Price, a.PriceS, a.Enabled, a.LastPrice, a.CreatedAt = dec(price), price.text, enabled == 1, last, parseTime(created)
		a.TriggeredAt = trig.ptr()
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAlert(ctx context.Context, userID, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM alerts WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ActiveAlertsForInstrument(ctx context.Context, instrumentID string) ([]Alert, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,instrument_id,symbol,condition,price,enabled,triggered_at,COALESCE(last_price,''),created_at
		FROM alerts WHERE instrument_id=? AND enabled=1 AND triggered_at IS NULL ORDER BY created_at`, instrumentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var last string
		var price decColumn
		var created timeColumn
		var enabled int
		var trig timeColumn
		if err := rows.Scan(&a.ID, &a.UserID, &a.InstrumentID, &a.Symbol, &a.Condition, &price, &enabled, &trig, &last, &created); err != nil {
			return nil, err
		}
		a.Price, a.PriceS, a.Enabled, a.LastPrice, a.CreatedAt = dec(price), price.text, enabled == 1, last, parseTime(created)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) TriggerAlert(ctx context.Context, id, price string) error {
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET triggered_at=?,last_price=?,updated_at=? WHERE id=? AND triggered_at IS NULL`,
		fmtTime(now), price, fmtTime(now), id)
	return err
}

func (s *Store) CreateNotification(ctx context.Context, userID, kind, title, body string, data map[string]any) (Notification, error) {
	return s.CreateNotificationDedup(ctx, userID, kind, title, body, data, "")
}

// CreateNotificationDedup inserts a notification at most once per user and
// dedupe key. An empty dedupe key always inserts.
func (s *Store) CreateNotificationDedup(ctx context.Context, userID, kind, title, body string, data map[string]any, dedupeKey string) (Notification, error) {
	n := Notification{ID: NewID("ntf"), UserID: userID, Kind: kind, Title: title, Body: body, Data: data, CreatedAt: s.now()}
	if n.Data == nil {
		n.Data = map[string]any{}
	}
	result, err := s.DB.ExecContext(ctx, `INSERT INTO notifications(id,user_id,kind,title,body,data_json,dedupe_key,created_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id, dedupe_key) WHERE dedupe_key<>'' DO NOTHING`,
		n.ID, userID, kind, title, body, mustJSON(n.Data), dedupeKey, fmtTime(n.CreatedAt))
	if err == nil && s.NotificationChanged != nil {
		if changed, _ := result.RowsAffected(); changed > 0 {
			s.NotificationChanged(userID, kind)
		}
	}
	return n, err
}

func (s *Store) Notifications(ctx context.Context, userID string, limit int, unreadOnly bool) ([]Notification, error) {
	return s.NotificationsPage(ctx, userID, time.Time{}, "", limit, unreadOnly)
}

// NotificationsPage is keyset-paginated newest-first. before/beforeID is the
// last row of the previous page (createdAt, id); zero starts at the newest.
func (s *Store) NotificationsPage(ctx context.Context, userID string, before time.Time, beforeID string, limit int, unreadOnly bool) ([]Notification, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where := `user_id=?`
	args := []any{userID}
	if unreadOnly {
		where += ` AND read_at IS NULL`
	}
	if !before.IsZero() {
		where += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		ts := fmtTime(before)
		args = append(args, ts, ts, beforeID)
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,kind,title,body,data_json,read_at,created_at FROM notifications WHERE `+where+` ORDER BY created_at DESC,id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var data string
		var created timeColumn
		var read timeColumn
		if err := rows.Scan(&n.ID, &n.UserID, &n.Kind, &n.Title, &n.Body, &data, &read, &created); err != nil {
			return nil, err
		}
		n.Data = map[string]any{}
		_ = unmarshalJSON(data, &n.Data)
		n.CreatedAt = parseTime(created)
		n.ReadAt = read.ptr()
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) MarkNotificationsRead(ctx context.Context, userID string, ids []string) error {
	now := fmtTime(s.now())
	var changed int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		query := `UPDATE notifications SET read_at=? WHERE user_id=? AND read_at IS NULL`
		if len(ids) == 0 {
			res, err := tx.ExecContext(ctx, query, now, userID)
			if err != nil {
				return err
			}
			changed, err = res.RowsAffected()
			return err
		}
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, query+` AND id=?`, now, userID, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			changed += n
		}
		return nil
	})
	if err == nil && changed > 0 && s.NotificationChanged != nil {
		s.NotificationChanged(userID, "")
	}
	return err
}

func (s *Store) UserIDsHoldingInstrument(ctx context.Context, instrumentID string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT a.user_id FROM holdings h JOIN accounts a ON a.id=h.account_id
		WHERE h.instrument_id=? AND h.quantity<>'0'`, instrumentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) ChartPrefs(ctx context.Context, accountID, instrumentID string) (map[string]any, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT prefs_json FROM chart_prefs WHERE account_id=? AND instrument_id=? ORDER BY updated_at DESC LIMIT 1`, accountID, instrumentID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	_ = unmarshalJSON(data, &out)
	return out, nil
}

func (s *Store) SaveChartPrefs(ctx context.Context, accountID, instrumentID string, prefs map[string]any) error {
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO chart_prefs(account_id,instrument_id,prefs_json,updated_at) VALUES(?,?,?,?)`,
		accountID, instrumentID, mustJSON(prefs), fmtTime(now))
	return err
}

func (s *Store) AddJournalNote(ctx context.Context, userID, accountID, instrumentID, orderID, body string) (map[string]any, error) {
	now := s.now()
	id := NewID("jrn")
	_, err := s.DB.ExecContext(ctx, `INSERT INTO journal_notes(id,user_id,account_id,instrument_id,order_id,body,created_at) VALUES(?,?,?,?,?,?,?)`,
		id, userID, accountID, instrumentID, orderID, body, fmtTime(now))
	return map[string]any{"id": id, "accountId": accountID, "instrumentId": instrumentID, "orderId": orderID, "body": body, "createdAt": now}, err
}

func (s *Store) Journal(ctx context.Context, userID, accountID, orderID, instrumentID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := `user_id=?`
	args := []any{userID}
	if accountID != "" {
		where += ` AND account_id=?`
		args = append(args, accountID)
	}
	if orderID != "" {
		where += ` AND order_id=?`
		args = append(args, orderID)
	}
	if instrumentID != "" {
		where += ` AND instrument_id=?`
		args = append(args, instrumentID)
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT id,account_id,instrument_id,order_id,body,created_at FROM journal_notes WHERE `+where+` ORDER BY created_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, aid, iid, oid, body, at string
		if err := rows.Scan(&id, &aid, &iid, &oid, &body, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "accountId": aid, "instrumentId": iid, "orderId": oid, "body": body, "createdAt": at})
	}
	return out, rows.Err()
}

// LegacyNotice is a stored notification whose text predates the current
// wording (see application.RewriteLegacyNotices).
type LegacyNotice struct {
	ID   string
	Kind string
	Data map[string]any
}

// LegacyExecutionNotices returns execution notices still titled with the
// bare "約定" of earlier builds.
func (s *Store) LegacyExecutionNotices(ctx context.Context, limit int) ([]LegacyNotice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,kind,data_json FROM notifications WHERE kind='EXECUTION' AND title='約定' LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LegacyNotice
	for rows.Next() {
		var n LegacyNotice
		var raw string
		if err := rows.Scan(&n.ID, &n.Kind, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &n.Data)
		out = append(out, n)
	}
	return out, rows.Err()
}

// RewordNotice replaces a notice's title and body (text only).
func (s *Store) RewordNotice(ctx context.Context, id, title, body string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE notifications SET title=?,body=? WHERE id=?`, title, body, id)
	return err
}
