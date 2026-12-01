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
	var lot, updated string
	var active int
	err := tx.QueryRowContext(ctx, `SELECT id,market,exchange,local_symbol,provider_symbol,name,currency,quote_type,lot_size,active,updated_at
		FROM instruments WHERE id=?`, id).Scan(&in.ID, &in.Market, &in.Exchange, &in.LocalSymbol, &in.ProviderSymbol, &in.Name, &in.Currency, &in.QuoteType, &lot, &active, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Instrument{}, ErrNotFound
	}
	in.LotSize, in.LotSizeS, in.Active, in.UpdatedAt = dec(lot), lot, active == 1, parseTime(updated)
	return in, err
}

func (s *Store) FXRateTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, error) {
	var p string
	err := tx.QueryRowContext(ctx, `SELECT price FROM quotes WHERE instrument_id='FX:USDJPY'`).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, Err("FX_UNAVAILABLE", "USD/JPY is unavailable", 503)
	}
	if err != nil {
		return decimal.Zero, err
	}
	d := dec(p)
	if !d.IsPositive() {
		return decimal.Zero, Err("FX_UNAVAILABLE", "USD/JPY is invalid", 503)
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
