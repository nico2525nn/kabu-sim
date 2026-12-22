package storage

import (
	"context"
	"time"
)

func (s *Store) AllAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,name,mode,initial_currency,rule_profile,rule_version,version,created_at,updated_at FROM accounts ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var created, updated timeColumn
		if err := rows.Scan(&a.ID, &a.UserID, &a.Name, &a.Mode, &a.InitialCurrency, &a.RuleProfile, &a.RuleVersion, &a.Version, &created, &updated); err != nil {
			return nil, err
		}
		a.CreatedAt, a.UpdatedAt = parseTime(created), parseTime(updated)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) UsersWithDailySummary(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id FROM user_settings WHERE daily_summary=1`)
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

func (s *Store) HeldInstrumentIDs(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT instrument_id FROM holdings WHERE quantity<>'0'
		UNION SELECT DISTINCT instrument_id FROM margin_positions WHERE status='OPEN'`)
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

func (s *Store) LastInterestAccrual(ctx context.Context, accountID string) (time.Time, error) {
	var t timeColumn
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(interest_last_accrued_at),'') FROM margin_positions WHERE account_id=? AND status='OPEN'`, accountID).Scan(&t)
	if err != nil {
		return time.Time{}, err
	}
	return parseTime(t), nil
}

func (s *Store) CorporateActionInstrumentIDs(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT instrument_id FROM holdings WHERE quantity<>'0'
		UNION SELECT DISTINCT instrument_id FROM margin_positions WHERE status='OPEN'
		UNION SELECT DISTINCT instrument_id FROM orders WHERE status IN ('PENDING','ACTIVE')`)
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
