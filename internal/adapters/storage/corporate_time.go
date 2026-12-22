package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/rules"
)

// marketLocalStart returns 00:00 on the given provider date in the market's
// timezone, converted to UTC. Corporate actions are effective at the start of
// the ex-date in the listing market, not at 00:00 UTC.
func (s *Store) marketLocalStart(market rules.Market, date string) (time.Time, error) {
	loc, err := s.Rules.Location(market)
	if err != nil {
		return time.Time{}, err
	}
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: date %q", ErrCorrupt, date)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc).UTC(), nil
}

func (s *Store) actionEffectiveStart(ctx context.Context, tx *sql.Tx, a CorporateAction) (time.Time, error) {
	in, err := s.InstrumentTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return time.Time{}, err
	}
	return s.marketLocalStart(in.Market, a.ExDate)
}

func (s *Store) actionPayStart(ctx context.Context, tx *sql.Tx, a CorporateAction) (time.Time, bool, error) {
	if a.PayDate == "" {
		return time.Time{}, false, nil
	}
	in, err := s.InstrumentTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return time.Time{}, false, err
	}
	t, err := s.marketLocalStart(in.Market, a.PayDate)
	return t, err == nil, err
}

// split is a stock split at the start of its ex-date in the market's time zone.
type split struct {
	at      time.Time
	ratio   decimal.Decimal
	applied bool
}

// splitsTx reads every split of the instrument, oldest first. A split that
// cannot be read is an error: leaving one out would misstate every holding.
func (s *Store) splitsTx(ctx context.Context, tx *sql.Tx, instrumentID string) ([]split, error) {
	in, err := s.InstrumentTx(ctx, tx, instrumentID)
	if err != nil {
		return nil, err
	}
	out := []split{}
	err = forEachRow(ctx, tx, func(rows *sql.Rows) error {
		var date string
		var ratio decColumn
		var applied sql.NullString
		if err := rows.Scan(&date, &ratio, &applied); err != nil {
			return err
		}
		at, err := s.marketLocalStart(in.Market, date)
		if err == nil && !dec(ratio).IsPositive() {
			err = fmt.Errorf("%w: split ratio %q", ErrCorrupt, ratio.text)
		}
		out = append(out, split{at: at, ratio: dec(ratio), applied: applied.Valid})
		return err
	}, `SELECT ex_date,ratio,applied_at FROM corporate_actions WHERE instrument_id=? AND action_type='SPLIT' ORDER BY ex_date,id`, instrumentID)
	return out, err
}
