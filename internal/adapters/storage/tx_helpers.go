package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/shopspring/decimal"
)

func (s *Store) Instrument(ctx context.Context, id string) (Instrument, error) {
	return s.instrument(ctx, s.DB, id)
}

func (s *Store) InstrumentTx(ctx context.Context, tx *sql.Tx, id string) (Instrument, error) {
	return s.instrument(ctx, tx, id)
}

func (s *Store) instrument(ctx context.Context, q querier, id string) (Instrument, error) {
	var in Instrument
	err := scanInstrument(q.QueryRowContext(ctx, `SELECT `+instrumentCols+` FROM instruments WHERE id=?`, id), &in)
	if errors.Is(err, sql.ErrNoRows) {
		return Instrument{}, ErrNotFound
	}
	return in, err
}

func (s *Store) FXRateTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, error) {
	rate, _, err := s.latestFX(ctx, tx)
	return rate, err
}
