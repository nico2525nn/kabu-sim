package storage

import (
	"context"
	"database/sql"
	"time"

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
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return time.Time{}, err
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
