package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

func (s *Store) LatestFX(ctx context.Context) (decimal.Decimal, time.Time, error) {
	return s.latestFX(ctx, s.DB)
}

func (s *Store) LatestFXTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, time.Time, error) {
	return s.latestFX(ctx, tx)
}

// latestFX is the only reader of the USD/JPY rate. No usable rate is always the
// FX_UNAVAILABLE error, never a number a caller could calculate with.
func (s *Store) latestFX(ctx context.Context, q querier) (decimal.Decimal, time.Time, error) {
	var p decColumn
	var t timeColumn
	err := q.QueryRowContext(ctx, `SELECT price,market_time FROM quotes WHERE instrument_id='FX:USDJPY'`).Scan(&p, &t)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, time.Time{}, err
	}
	rate := dec(p)
	if !rate.IsPositive() {
		return decimal.Zero, time.Time{}, Err(fxUnavailable, "為替レートをまだ取得できていません。しばらくしてからやり直してください", 503)
	}
	return rate, parseTime(t), nil
}

const fxUnavailable = "FX_UNAVAILABLE"

// FXUnavailable reports whether err means that no USD/JPY rate is known yet,
// as opposed to a failure to read it.
func FXUnavailable(err error) bool {
	var app *AppError
	return errors.As(err, &app) && app.Code == fxUnavailable
}

func (s *Store) SetFX(ctx context.Context, rate decimal.Decimal, marketTime, source string) error {
	if !rate.IsPositive() {
		return errors.New("invalid FX rate")
	}
	mt, err := time.Parse(time.RFC3339Nano, marketTime)
	if err != nil {
		return err
	}
	now := s.now()
	_, err = s.DB.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,previous_close,currency,market_time,provider_time,received_at,source,price_basis,market_state,raw_json)
		VALUES('FX:USDJPY',?, '0','JPY',?,?,?,?, 'TRADED','OPEN', '{}')
		ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,market_time=excluded.market_time,provider_time=excluded.provider_time,
		received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,market_state='OPEN',stale=0`,
		rate.String(), fmtSortable(mt), fmtSortable(mt), fmtSortable(now), source)
	return err
}

// SetFXOrdered applies the same source-event ordering as equity quotes. A
// future timestamp or an older provider event cannot overwrite the latest FX
// quote used by valuation and settlement.
func (s *Store) SetFXOrdered(ctx context.Context, rate decimal.Decimal, marketTime, source string) (bool, error) {
	if !rate.IsPositive() {
		return false, errors.New("invalid FX rate")
	}
	mt, err := time.Parse(time.RFC3339Nano, marketTime)
	if err != nil {
		return false, err
	}
	now := s.now()
	future := now.Add(MaxQuoteClockSkew)
	if mt.After(future) {
		return false, nil
	}
	stale := FXQuoteStale(now, mt)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,previous_close,currency,market_time,provider_time,received_at,source,price_basis,market_state,stale,raw_json)
		VALUES('FX:USDJPY',?, '0','JPY',?,?,?,?, 'TRADED','OPEN',?, '{}')
		ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,market_time=excluded.market_time,provider_time=excluded.provider_time,
		received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,market_state='OPEN',stale=excluded.stale
		WHERE excluded.market_time>=quotes.market_time OR quotes.market_time>?`,
		rate.String(), fmtSortable(mt), fmtSortable(mt), fmtSortable(now), source, boolInt(stale), fmtSortable(future))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func FXQuoteStale(now, marketTime time.Time) bool {
	return now.Sub(marketTime) > 15*time.Minute
}

func (s *Store) fundingJPYTx(ctx context.Context, tx *sql.Tx, currency money.Currency, amount decimal.Decimal) (decimal.Decimal, error) {
	if currency != money.USD || amount.IsZero() {
		return amount.Round(0), nil
	}
	fx, err := s.FXRateTx(ctx, tx)
	if err != nil {
		return decimal.Zero, err
	}
	return amount.Mul(fx).Round(0), nil
}
