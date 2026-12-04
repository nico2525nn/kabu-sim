package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// JPListing is one row of the exchange's listed-company file.
type JPListing struct {
	Code    string
	Name    string
	Segment string // プライム / スタンダード / グロース ...
	Sector  string // 33-sector classification
	Common  bool   // domestic common stock (内国株式)
}

// NormalizeWidth folds full-width ASCII and the ideographic space to their
// half-width forms, so "ＫＤＤＩ" and "KDDI" are the same name and query.
func NormalizeWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '　':
			return ' '
		case r >= '！' && r <= '～':
			return r - 0xFEE0
		}
		return r
	}, s)
}

// JPListingsUpdatedAt reports when the listing file was last applied.
func (s *Store) JPListingsUpdatedAt(ctx context.Context) (time.Time, error) {
	var t sql.NullString
	if err := s.DB.QueryRowContext(ctx, `SELECT MAX(updated_at) FROM jp_listings`).Scan(&t); err != nil {
		return time.Time{}, err
	}
	if !t.Valid {
		return time.Time{}, nil
	}
	return parseTime(t.String), nil
}

// ApplyJPListings stores the listing names and gives every domestic common
// stock an instrument row, so Japanese names are shown and searchable even
// for stocks that no ranking or provider search has returned yet. Existing
// instruments keep their provider symbol, quote type and activity.
func (s *Store) ApplyJPListings(ctx context.Context, listings []JPListing) (int, error) {
	now := fmtTime(s.now())
	applied := 0
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		for _, l := range listings {
			code := strings.TrimSpace(l.Code)
			name := strings.TrimSpace(NormalizeWidth(l.Name))
			if code == "" || name == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO jp_listings(code,name,segment,sector,updated_at) VALUES(?,?,?,?,?)
				ON CONFLICT(code) DO UPDATE SET name=excluded.name,segment=excluded.segment,sector=excluded.sector,updated_at=excluded.updated_at`,
				code, name, l.Segment, l.Sector, now); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `UPDATE instruments SET name_en=CASE WHEN name_en='' THEN name ELSE name_en END,
				name=?,segment=?,sector=? WHERE market='JP' AND local_symbol=?`, name, l.Segment, l.Sector, code)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 && l.Common {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO instruments(id,market,exchange,local_symbol,provider_symbol,name,currency,quote_type,lot_size,active,created_at,updated_at,name_en,segment,sector)
					VALUES(?,?,?,?,?,?,?,?,?,1,?,?,'',?,?)`,
					"JP:"+code, rules.JP, "JPX", code, code+".T", name, money.JPY, "EQUITY", decimal.NewFromInt(100).String(), now, now, l.Segment, l.Sector); err != nil {
					return err
				}
			}
			applied++
		}
		// Update display copies once per table. Orders and holdings do not
		// have a general instrument-leading index for an update per listing.
		for _, table := range []string{"holdings", "orders", "margin_positions"} {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` AS item SET name=listing.name
				FROM jp_listings AS listing
				WHERE item.instrument_id LIKE 'JP:%' AND listing.code=substr(item.instrument_id,4)
				AND listing.updated_at=? AND item.name<>listing.name`, now); err != nil {
				return err
			}
		}
		return nil
	})
	return applied, err
}
