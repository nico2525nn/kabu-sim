package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"createdAt"`
	DisabledAt   *time.Time `json:"disabledAt,omitempty"`
}

type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	TokenHash  string     `json:"-"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastSeenAt time.Time  `json:"lastSeenAt"`
	UserAgent  string     `json:"userAgent"`
	IP         string     `json:"ip"`
	RevokedAt  *time.Time `json:"revokedAt,omitempty"`
}

type Settings struct {
	UserID        string         `json:"userId"`
	Density       string         `json:"density"`
	Notifications map[string]any `json:"notifications"`
	DailySummary  bool           `json:"dailySummary"`
	Timezone      string         `json:"timezone"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func (s *Store) CreateUser(ctx context.Context, email, passwordHash string) (User, error) {
	now := s.now()
	u := User{ID: NewID("usr"), Email: NormalizeEmail(email), PasswordHash: passwordHash, CreatedAt: now}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO users(id,email,password_hash,created_at) VALUES(?,?,?,?)`,
			u.ID, u.Email, u.PasswordHash, fmtTime(now)); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return Err("EMAIL_TAKEN", "このメールアドレスは使用されています", 409)
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO user_settings(user_id,density,notifications_json,daily_summary,timezone,updated_at)
			VALUES(?, 'BEGINNER', '{}', 0, 'Asia/Tokyo', ?)`, u.ID, fmtTime(now))
		return err
	})
	return u, err
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	var created string
	var disabled sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,email,password_hash,created_at,disabled_at FROM users WHERE email=?`, NormalizeEmail(email)).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &created, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	u.CreatedAt = parseTime(created)
	if disabled.Valid {
		t := parseTime(disabled.String)
		u.DisabledAt = &t
	}
	return u, err
}

func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	var u User
	var created string
	var disabled sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,email,password_hash,created_at,disabled_at FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &created, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	u.CreatedAt = parseTime(created)
	if disabled.Valid {
		t := parseTime(disabled.String)
		u.DisabledAt = &t
	}
	return u, err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)
	return err
}

func (s *Store) CreateSession(ctx context.Context, userID, tokenHash string, expires time.Time, ua, ip string) (Session, error) {
	now := s.now()
	sess := Session{ID: NewID("ses"), UserID: userID, TokenHash: tokenHash, CreatedAt: now, ExpiresAt: expires, LastSeenAt: now, UserAgent: truncate(ua, 300), IP: ip}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(id,user_id,token_hash,created_at,expires_at,last_seen_at,user_agent,ip)
		VALUES(?,?,?,?,?,?,?,?)`, sess.ID, userID, tokenHash, fmtTime(now), fmtTime(expires), fmtTime(now), sess.UserAgent, sess.IP)
	return sess, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// SessionByTokenHash returns a live session and its user. It updates last seen
// at most once per minute to avoid a write on every request.
func (s *Store) SessionByTokenHash(ctx context.Context, hash string) (Session, User, error) {
	var sess Session
	var u User
	var created, expires, last, ucreated string
	var revoked, disabled sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.token_hash,s.created_at,s.expires_at,s.last_seen_at,s.user_agent,s.ip,s.revoked_at,
		u.id,u.email,u.password_hash,u.created_at,u.disabled_at
		FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=?`, hash).
		Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &created, &expires, &last, &sess.UserAgent, &sess.IP, &revoked,
			&u.ID, &u.Email, &u.PasswordHash, &ucreated, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, User{}, ErrNotFound
	}
	if err != nil {
		return Session{}, User{}, err
	}
	sess.CreatedAt, sess.ExpiresAt, sess.LastSeenAt = parseTime(created), parseTime(expires), parseTime(last)
	u.CreatedAt = parseTime(ucreated)
	if revoked.Valid {
		t := parseTime(revoked.String)
		sess.RevokedAt = &t
	}
	if disabled.Valid {
		t := parseTime(disabled.String)
		u.DisabledAt = &t
	}
	now := s.now()
	if sess.RevokedAt != nil || u.DisabledAt != nil || !sess.ExpiresAt.After(now) {
		return Session{}, User{}, ErrNotFound
	}
	if now.Sub(sess.LastSeenAt) > time.Minute {
		_, _ = s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at=? WHERE id=?`, fmtTime(now), sess.ID)
		sess.LastSeenAt = now
	}
	return sess, u, nil
}

func (s *Store) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,created_at,expires_at,last_seen_at,user_agent,ip,revoked_at
		FROM sessions WHERE user_id=? ORDER BY last_seen_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var created, expires, last string
		var revoked sql.NullString
		if err := rows.Scan(&x.ID, &x.UserID, &created, &expires, &last, &x.UserAgent, &x.IP, &revoked); err != nil {
			return nil, err
		}
		x.CreatedAt, x.ExpiresAt, x.LastSeenAt = parseTime(created), parseTime(expires), parseTime(last)
		if revoked.Valid {
			t := parseTime(revoked.String)
			x.RevokedAt = &t
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) RevokeSession(ctx context.Context, userID, sessionID string) error {
	now := s.now()
	res, err := s.DB.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND user_id=? AND revoked_at IS NULL`, fmtTime(now), sessionID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RevokeSessionByID(ctx context.Context, sessionID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=?`, s.nowString(), sessionID)
	return err
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID, keepID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE user_id=? AND id<>? AND revoked_at IS NULL`, s.nowString(), userID, keepID)
	return err
}

func (s *Store) UpdatePassword(ctx context.Context, userID, hash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash=? WHERE id=?`, hash, userID)
	return err
}

func (s *Store) Settings(ctx context.Context, userID string) (Settings, error) {
	return readSettings(ctx, s.DB, userID)
}

func readSettings(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID string) (Settings, error) {
	var x Settings
	var updated, notif string
	err := db.QueryRowContext(ctx, `SELECT user_id,density,notifications_json,daily_summary,timezone,updated_at FROM user_settings WHERE user_id=?`, userID).
		Scan(&x.UserID, &x.Density, &notif, &x.DailySummary, &x.Timezone, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{UserID: userID, Density: "BEGINNER", Notifications: map[string]any{}, Timezone: "Asia/Tokyo"}, nil
	}
	x.UpdatedAt = parseTime(updated)
	x.Notifications = map[string]any{}
	_ = unmarshalJSON(notif, &x.Notifications)
	return x, err
}

type SettingsPatch struct {
	Density       string         `json:"density"`
	Notifications map[string]any `json:"notifications"`
	DailySummary  *bool          `json:"dailySummary"`
	Timezone      string         `json:"timezone"`
}

func (s *Store) UpdateSettings(ctx context.Context, userID string, patch SettingsPatch) (Settings, error) {
	if patch.Density != "" && patch.Density != "BEGINNER" && patch.Density != "DETAIL" {
		return Settings{}, Err("VALIDATION", "density must be BEGINNER or DETAIL", 400)
	}
	if patch.Timezone != "" {
		if _, err := time.LoadLocation(patch.Timezone); err != nil {
			return Settings{}, Err("VALIDATION", "unknown timezone", 400)
		}
	}
	var settings Settings
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		current, err := readSettings(ctx, tx, userID)
		if err != nil {
			return err
		}
		if patch.Density != "" {
			current.Density = patch.Density
		}
		if patch.Timezone != "" {
			current.Timezone = patch.Timezone
		}
		if patch.DailySummary != nil {
			current.DailySummary = *patch.DailySummary
		}
		if current.Notifications == nil {
			current.Notifications = make(map[string]any)
		}
		for key, value := range patch.Notifications {
			current.Notifications[key] = value
		}
		current.UpdatedAt = s.now()
		_, err = tx.ExecContext(ctx, `INSERT INTO user_settings(user_id,density,notifications_json,daily_summary,timezone,updated_at)
			VALUES(?,?,?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET density=excluded.density,notifications_json=excluded.notifications_json,
			daily_summary=excluded.daily_summary,timezone=excluded.timezone,updated_at=excluded.updated_at`,
			userID, current.Density, mustJSON(current.Notifications), boolInt(current.DailySummary), current.Timezone, fmtTime(current.UpdatedAt))
		settings = current
		return err
	})
	return settings, err
}
