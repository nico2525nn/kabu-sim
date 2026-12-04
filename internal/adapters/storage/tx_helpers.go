package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/rules"
)

func (s *Store) InstrumentTx(ctx context.Context, tx *sql.Tx, id string) (Instrument, error) {
	var in Instrument
	err := scanInstrument(tx.QueryRowContext(ctx, `SELECT `+instrumentCols+` FROM instruments WHERE id=?`, id), &in)
	if errors.Is(err, sql.ErrNoRows) {
		return Instrument{}, ErrNotFound
	}
	return in, err
}

func (s *Store) FXRateTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, error) {
	var p string
	err := tx.QueryRowContext(ctx, `SELECT price FROM quotes WHERE instrument_id='FX:USDJPY'`).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, Err("FX_UNAVAILABLE", "為替レートを取得できません。しばらくしてからやり直してください", 503)
	}
	if err != nil {
		return decimal.Zero, err
	}
	d := dec(p)
	if !d.IsPositive() {
		return decimal.Zero, Err("FX_UNAVAILABLE", "為替レートを確認できません。しばらくしてからやり直してください", 503)
	}
	return d, nil
}

func (s *Store) RuleProfileTx(ctx context.Context, tx *sql.Tx, version string) (rules.RuleSet, error) {
	var data string
	err := tx.QueryRowContext(ctx, `SELECT profile_json FROM rule_profiles WHERE version=?`, version).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return rules.RuleSet{}, ErrNotFound
	}
	if err != nil {
		return rules.RuleSet{}, err
	}
	var profile rules.RuleSet
	if err := json.Unmarshal([]byte(data), &profile); err != nil {
		return rules.RuleSet{}, err
	}
	return profile, nil
}
