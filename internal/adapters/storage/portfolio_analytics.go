package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
)

type PortfolioSnapshot struct {
	Day            string
	TotalAssetsJPY decimal.Decimal
	FundingJPY     decimal.Decimal
	Estimated      bool
}

type PortfolioActivity struct {
	Date      string `json:"date"`
	BuyFills  int    `json:"buyFills"`
	SellFills int    `json:"sellFills"`
}

func (s *Store) PortfolioOwners(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT user_id FROM accounts ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var owners []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		owners = append(owners, id)
	}
	return owners, rows.Err()
}

func (s *Store) SavePortfolioSnapshotTx(ctx context.Context, tx *sql.Tx, userID string, at time.Time, sample PortfolioSnapshot) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO portfolio_daily(user_id,day,captured_at_ns,total_assets_jpy,funding_jpy,estimated)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(user_id,day) DO UPDATE SET captured_at_ns=excluded.captured_at_ns,
			total_assets_jpy=excluded.total_assets_jpy,funding_jpy=excluded.funding_jpy,estimated=excluded.estimated
		WHERE excluded.captured_at_ns >= portfolio_daily.captured_at_ns`,
		userID, sample.Day, at.UnixNano(), sample.TotalAssetsJPY.StringFixed(0), sample.FundingJPY.StringFixed(0), sample.Estimated)
	return err
}

func (s *Store) PortfolioSnapshotsTx(ctx context.Context, tx *sql.Tx, userID, fromDay, beforeDay string) ([]PortfolioSnapshot, error) {
	rows, err := tx.QueryContext(ctx, `SELECT day,total_assets_jpy,funding_jpy,estimated FROM portfolio_daily
		WHERE user_id=? AND day>=? AND day<? ORDER BY day`, userID, fromDay, beforeDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := make([]PortfolioSnapshot, 0)
	for rows.Next() {
		var sample PortfolioSnapshot
		var total, funding decColumn
		if err := rows.Scan(&sample.Day, &total, &funding, &sample.Estimated); err != nil {
			return nil, err
		}
		sample.TotalAssetsJPY, sample.FundingJPY = dec(total), dec(funding)
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

// PortfolioActivityTx groups instrument executions by the same Tokyo date as
// valuation records. Comparing UTC second prefixes includes the entire first
// day even when recorded timestamps have optional fractional seconds.
func (s *Store) PortfolioActivityTx(ctx context.Context, tx *sql.Tx, userID string, from, before time.Time) ([]PortfolioActivity, error) {
	const timestamp = "2006-01-02T15:04:05"
	rows, err := tx.QueryContext(ctx, `SELECT date(substr(f.filled_at,1,19), '+9 hours'),
			count(CASE WHEN f.side='BUY' THEN 1 END), count(CASE WHEN f.side='SELL' THEN 1 END)
		FROM accounts a JOIN fills f ON f.account_id=a.id
		WHERE a.user_id=? AND f.filled_at>=? AND f.filled_at<? GROUP BY 1 ORDER BY 1`,
		userID, from.UTC().Format(timestamp), before.UTC().Format(timestamp))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := make([]PortfolioActivity, 0)
	for rows.Next() {
		var day PortfolioActivity
		if err := rows.Scan(&day.Date, &day.BuyFills, &day.SellFills); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}
