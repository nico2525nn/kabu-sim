package storage

import (
	"context"
	"time"
)

func (s *Store) RecordLatency(ctx context.Context, instrumentID, source, path string, marketTime, receivedAt, processedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO latency_metrics(instrument_id,source,path,market_time,received_at,processed_at,provider_lag_ms,internal_lag_ms)
		VALUES(?,?,?,?,?,?,?,?)`, instrumentID, source, path, fmtTime(marketTime), fmtTime(receivedAt), fmtTime(processedAt),
		processedAt.Sub(marketTime).Milliseconds(), processedAt.Sub(receivedAt).Milliseconds())
	if err != nil {
		return err
	}
	// Bounded local metric history; raw observations remain in their own table.
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM latency_metrics WHERE id < (SELECT COALESCE(MAX(id),0)-5000 FROM latency_metrics)`)
	return nil
}

type LatencyPoint struct {
	InstrumentID  string `json:"instrumentId"`
	Source        string `json:"source"`
	Path          string `json:"path"`
	MarketTime    string `json:"marketTime"`
	ReceivedAt    string `json:"receivedAt"`
	ProcessedAt   string `json:"processedAt"`
	ProviderLagMS int64  `json:"providerLagMs"`
	InternalLagMS int64  `json:"internalLagMs"`
}

func (s *Store) RecentLatency(ctx context.Context, limit int) ([]LatencyPoint, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT instrument_id,source,path,market_time,received_at,processed_at,provider_lag_ms,internal_lag_ms FROM latency_metrics ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LatencyPoint{}
	for rows.Next() {
		var p LatencyPoint
		if err := rows.Scan(&p.InstrumentID, &p.Source, &p.Path, &p.MarketTime, &p.ReceivedAt, &p.ProcessedAt, &p.ProviderLagMS, &p.InternalLagMS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
