package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Instrument struct {
	ID             string          `json:"id"`
	Market         rules.Market    `json:"market"`
	Exchange       string          `json:"exchange"`
	LocalSymbol    string          `json:"localSymbol"`
	ProviderSymbol string          `json:"-"`
	Name           string          `json:"name"`
	Currency       money.Currency  `json:"currency"`
	QuoteType      string          `json:"quoteType"`
	LotSize        decimal.Decimal `json:"-"`
	LotSizeS       string          `json:"lotSize"`
	Active         bool            `json:"active"`
	UpdatedAt      time.Time       `json:"updatedAt"`
	// JP listings carry the exchange's Japanese name, market segment and
	// 33-sector classification (JPX listed-company file).
	NameEN  string `json:"nameEn,omitempty"`
	Segment string `json:"segment,omitempty"`
	Sector  string `json:"sector,omitempty"`
}

const instrumentCols = `id,market,exchange,local_symbol,provider_symbol,name,currency,quote_type,lot_size,active,updated_at,name_en,segment,sector`

type rowScanner interface{ Scan(dest ...any) error }

func scanInstrument(row rowScanner, in *Instrument) error {
	var lot decColumn
	var updated timeColumn
	var active int
	if err := row.Scan(&in.ID, &in.Market, &in.Exchange, &in.LocalSymbol, &in.ProviderSymbol, &in.Name, &in.Currency, &in.QuoteType, &lot, &active, &updated,
		&in.NameEN, &in.Segment, &in.Sector); err != nil {
		return err
	}
	in.LotSize, in.LotSizeS, in.Active, in.UpdatedAt = dec(lot), lot.text, active == 1, parseTime(updated)
	return nil
}

type Quote struct {
	InstrumentID   string          `json:"instrumentId"`
	Price          decimal.Decimal `json:"-"`
	PriceS         string          `json:"price"`
	PreviousClose  decimal.Decimal `json:"-"`
	PreviousCloseS string          `json:"previousClose"`
	DayHigh        decimal.Decimal `json:"-"`
	DayHighS       string          `json:"dayHigh"`
	DayLow         decimal.Decimal `json:"-"`
	DayLowS        string          `json:"dayLow"`
	Volume         decimal.Decimal `json:"-"`
	VolumeS        string          `json:"volume"`
	Currency       money.Currency  `json:"currency"`
	MarketTime     time.Time       `json:"marketTime"`
	ProviderTime   time.Time       `json:"providerTime"`
	ReceivedAt     time.Time       `json:"receivedAt"`
	Source         string          `json:"source"`
	PriceBasis     string          `json:"priceBasis"`
	MarketState    string          `json:"marketState"`
	Stale          bool            `json:"stale"`
}

func (s *Store) UpsertInstrument(ctx context.Context, in Instrument) (Instrument, error) {
	if in.ID == "" {
		in.ID = marketIDPrefix(in.Market) + strings.ToUpper(strings.TrimSpace(in.LocalSymbol))
	}
	if in.LotSize.IsZero() {
		if in.Market == rules.JP {
			in.LotSize = decimal.NewFromInt(100)
		} else {
			in.LotSize = decimal.NewFromInt(1)
		}
	}
	now := s.now()
	if in.Currency == "" {
		if in.Market == rules.JP {
			in.Currency = money.JPY
		} else {
			in.Currency = money.USD
		}
	}
	in.UpdatedAt = now
	in.LotSizeS = in.LotSize.String()
	// Provider names are English; a JP code with an exchange listing keeps
	// its Japanese name, and the provider name stays searchable as name_en.
	in.NameEN = in.Name
	if in.Market == rules.JP {
		var name, segment, sector string
		err := s.DB.QueryRowContext(ctx, `SELECT name,segment,sector FROM jp_listings WHERE code=?`, in.LocalSymbol).Scan(&name, &segment, &sector)
		if err == nil && name != "" {
			in.Name, in.Segment, in.Sector = name, segment, sector
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Instrument{}, err
		}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO instruments(id,market,exchange,local_symbol,provider_symbol,name,currency,quote_type,lot_size,active,created_at,updated_at,name_en,segment,sector)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET exchange=excluded.exchange,local_symbol=excluded.local_symbol,provider_symbol=excluded.provider_symbol,
		name=excluded.name,currency=excluded.currency,quote_type=excluded.quote_type,lot_size=excluded.lot_size,active=excluded.active,updated_at=excluded.updated_at,
		name_en=excluded.name_en,segment=excluded.segment,sector=excluded.sector`,
		in.ID, in.Market, in.Exchange, in.LocalSymbol, in.ProviderSymbol, in.Name, in.Currency, in.QuoteType, in.LotSize.String(), boolInt(in.Active), fmtTime(now), fmtTime(now),
		in.NameEN, in.Segment, in.Sector)
	if err != nil {
		return Instrument{}, err
	}
	return in, nil
}

func marketIDPrefix(m rules.Market) string {
	if m == rules.JP {
		return "JP:"
	}
	return "US:"
}

func (s *Store) InstrumentByProvider(ctx context.Context, provider string) (Instrument, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM instruments WHERE provider_symbol=?`, provider).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Instrument{}, ErrNotFound
	}
	if err != nil {
		return Instrument{}, err
	}
	return s.Instrument(ctx, id)
}

func (s *Store) SearchInstruments(ctx context.Context, query string, market rules.Market, limit int) ([]Instrument, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	q := strings.ToLower(NormalizeWidth(strings.TrimSpace(query)))
	args := []any{q}
	where := `(instr(LOWER(name), ?1)>0 OR instr(LOWER(name_en), ?1)>0 OR instr(LOWER(local_symbol), ?1)>0) AND quote_type='EQUITY'`
	onExchange := func(m rules.Market) string {
		return `exchange IN ('','` + strings.Join(rules.Exchanges[m], `','`) + `')`
	}
	jpExchanges, usExchanges := onExchange(rules.JP), onExchange(rules.US)
	switch market {
	case rules.JP:
		where += ` AND market=? AND ` + jpExchanges
		args = append(args, market)
	case rules.US:
		where += ` AND market=? AND ` + usExchanges
		args = append(args, market)
	default:
		where += ` AND ((market='JP' AND ` + jpExchanges + `) OR (market='US' AND ` + usExchanges + `))`
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+instrumentCols+`
		FROM instruments WHERE `+where+`
		ORDER BY active DESC, CASE
			WHEN LOWER(local_symbol)=?1 THEN 0
			WHEN LOWER(name)=?1 OR LOWER(name_en)=?1 THEN 1
			WHEN instr(LOWER(local_symbol),?1)=1 THEN 2
			WHEN instr(LOWER(name),?1)=1 OR instr(LOWER(name_en),?1)=1 THEN 3
			ELSE 4
		END, length(name), name, id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instrument{}
	for rows.Next() {
		var in Instrument
		if err := scanInstrument(rows, &in); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) UpsertQuote(ctx context.Context, q Quote, rawJSON string) error {
	_, err := s.UpsertQuoteOrdered(ctx, q, rawJSON)
	return err
}

// MaxQuoteClockSkew tolerates small differences between provider and local clocks.
const MaxQuoteClockSkew = 2 * time.Minute

// UpsertQuoteOrdered stores a full quote and reports whether its price became
// the latest one. The price and the day's figures (previous close, range, volume,
// market state) have separate clocks: the live stream moves only the price, so a
// polled quote with an older price can still carry the newest daily figures.
//
// An older price arriving later is recorded as history but cannot become the
// latest price or drive execution. Equal timestamps remain correctable.
func (s *Store) UpsertQuoteOrdered(ctx context.Context, q Quote, rawJSON string) (bool, error) {
	return s.upsertQuote(ctx, q, rawJSON, true)
}

// UpsertPriceOrdered is UpsertQuoteOrdered for a source without daily figures.
// The stored ones stay as they are.
func (s *Store) UpsertPriceOrdered(ctx context.Context, q Quote, rawJSON string) (bool, error) {
	return s.upsertQuote(ctx, q, rawJSON, false)
}

// quoteNotOlder accepts an incoming quote (excluded) as the latest. Polling reports
// whole seconds, so such a time counts as the end of its second: the later arrival
// is the better guess, and a trade after a streamed one is not taken for older.
const quoteNotOlder = `(excluded.market_time>=quotes.market_time OR (substr(excluded.market_time,20)='.000000000Z'
	AND substr(excluded.market_time,1,19)=substr(quotes.market_time,1,19)))`

func (s *Store) upsertQuote(ctx context.Context, q Quote, rawJSON string, daily bool) (accepted bool, err error) {
	now := s.now()
	future := now.Add(MaxQuoteClockSkew)
	if q.MarketTime.IsZero() || q.MarketTime.After(future) {
		return false, nil
	}
	if q.ReceivedAt.IsZero() {
		q.ReceivedAt = now
	}
	if q.PriceBasis == "" {
		q.PriceBasis = "TRADED"
	}
	if q.Source == "" {
		q.Source = "unknown"
	}
	marketTime, providerTime, receivedAt := fmtSortable(q.MarketTime), fmtSortable(q.ProviderTime), fmtSortable(q.ReceivedAt)
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,currency,market_time,provider_time,received_at,source,price_basis,stale,raw_json)
			VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,currency=excluded.currency,market_time=excluded.market_time,
			provider_time=excluded.provider_time,received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,
			stale=excluded.stale,raw_json=excluded.raw_json
			WHERE `+quoteNotOlder+` OR quotes.market_time>?`,
			q.InstrumentID, decs(q.Price), q.Currency, marketTime, providerTime, receivedAt, q.Source, q.PriceBasis, boolInt(q.Stale), rawJSON, fmtSortable(future))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		accepted = n > 0
		if daily {
			if _, err := tx.ExecContext(ctx, `UPDATE quotes SET previous_close=?,day_high=?,day_low=?,volume=?,market_state=?,daily_time=?
				WHERE instrument_id=? AND (?>=daily_time OR daily_time>?)`,
				decs(q.PreviousClose), decs(q.DayHigh), decs(q.DayLow), decs(q.Volume), q.MarketState, marketTime,
				q.InstrumentID, marketTime, fmtSortable(future)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO observations(instrument_id,price,currency,market_time,provider_time,received_at,source,price_basis,stale)
			SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM observations WHERE instrument_id=? AND market_time=? AND price=? AND source=?)`,
			q.InstrumentID, decs(q.Price), q.Currency, marketTime, providerTime, receivedAt, q.Source, q.PriceBasis, boolInt(q.Stale),
			q.InstrumentID, marketTime, decs(q.Price), q.Source)
		return err
	})
	return accepted && err == nil, err
}

func scanQuote(row interface{ Scan(...any) error }) (Quote, error) {
	var q Quote
	var source, basis, state string
	var price, prev, high, low, vol decColumn
	var mt, pt, rt timeColumn
	var stale int
	err := row.Scan(&q.InstrumentID, &price, &prev, &high, &low, &vol, &q.Currency, &mt, &pt, &rt, &source, &basis, &state, &stale)
	if err != nil {
		return Quote{}, err
	}
	q.Price, q.PreviousClose, q.DayHigh, q.DayLow, q.Volume = dec(price), dec(prev), dec(high), dec(low), dec(vol)
	q.PriceS, q.PreviousCloseS, q.DayHighS, q.DayLowS, q.VolumeS = price.text, prev.text, high.text, low.text, vol.text
	q.MarketTime, q.ProviderTime, q.ReceivedAt = parseTime(mt), parseTime(pt), parseTime(rt)
	q.Source, q.PriceBasis, q.MarketState, q.Stale = source, basis, state, stale == 1
	return q, nil
}

var quoteCols = `instrument_id,price,previous_close,day_high,day_low,volume,currency,market_time,provider_time,received_at,source,price_basis,market_state,stale`

func (s *Store) Quote(ctx context.Context, instrumentID string) (Quote, error) {
	return s.quote(ctx, s.DB, instrumentID)
}

func (s *Store) QuoteTx(ctx context.Context, tx *sql.Tx, instrumentID string) (Quote, error) {
	return s.quote(ctx, tx, instrumentID)
}

func (s *Store) quote(ctx context.Context, q querier, instrumentID string) (Quote, error) {
	out, err := scanQuote(q.QueryRowContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id=?`, instrumentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Quote{}, ErrNotFound
	}
	return out, err
}

func (s *Store) Quotes(ctx context.Context, ids []string) (map[string]Quote, error) {
	return s.quotes(ctx, s.DB, ids)
}

func (s *Store) QuotesTx(ctx context.Context, tx *sql.Tx, ids []string) (map[string]Quote, error) {
	return s.quotes(ctx, tx, ids)
}

func (s *Store) quotes(ctx context.Context, q querier, ids []string) (map[string]Quote, error) {
	out := map[string]Quote{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		quote, err := scanQuote(rows)
		if err != nil {
			return nil, err
		}
		out[quote.InstrumentID] = quote
	}
	return out, rows.Err()
}

// PruneObservations deletes observations received before cutoff, a bounded batch
// per call so that a large backlog never holds the only connection for long.
func (s *Store) PruneObservations(ctx context.Context, cutoff time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM observations WHERE id IN (
		SELECT id FROM observations WHERE received_at<? ORDER BY received_at LIMIT 5000)`, fmtSortable(cutoff))
	return err
}

func (s *Store) SaveBars(ctx context.Context, instrumentID, interval, rng string, adjusted bool, basis string, data []byte, provider string, expires time.Time) error {
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO bars_cache(instrument_id,interval,range,adjusted,price_basis,data_json,provider,fetched_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(instrument_id,interval,range,adjusted) DO UPDATE SET price_basis=excluded.price_basis,data_json=excluded.data_json,provider=excluded.provider,
		fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		instrumentID, interval, rng, boolInt(adjusted), basis, string(data), provider, fmtTime(now), fmtTime(expires))
	return err
}

func (s *Store) GetBars(ctx context.Context, instrumentID, interval, rng string, adjusted bool) ([]byte, string, time.Time, time.Time, bool, error) {
	var data, basis string
	var fetched, expires timeColumn
	err := s.DB.QueryRowContext(ctx, `SELECT data_json,price_basis,fetched_at,expires_at FROM bars_cache WHERE instrument_id=? AND interval=? AND range=? AND adjusted=?`,
		instrumentID, interval, rng, boolInt(adjusted)).Scan(&data, &basis, &fetched, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", time.Time{}, time.Time{}, false, nil
	}
	if err != nil {
		return nil, "", time.Time{}, time.Time{}, false, err
	}
	return []byte(data), basis, parseTime(fetched), parseTime(expires), true, nil
}

func (s *Store) SaveCompany(ctx context.Context, instrumentID string, data []byte, provider string, expires time.Time) error {
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO company_cache(instrument_id,data_json,provider,fetched_at,expires_at) VALUES(?,?,?,?,?)
		ON CONFLICT(instrument_id) DO UPDATE SET data_json=excluded.data_json,provider=excluded.provider,fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		instrumentID, string(data), provider, fmtTime(now), fmtTime(expires))
	return err
}

func (s *Store) GetCompany(ctx context.Context, instrumentID string) ([]byte, time.Time, time.Time, bool, error) {
	var data string
	var fetched, expires timeColumn
	err := s.DB.QueryRowContext(ctx, `SELECT data_json,fetched_at,expires_at FROM company_cache WHERE instrument_id=?`, instrumentID).Scan(&data, &fetched, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, time.Time{}, false, err
	}
	return []byte(data), parseTime(fetched), parseTime(expires), true, nil
}

func (s *Store) SaveRanking(ctx context.Context, key string, data []byte, provider string, expires time.Time) error {
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ranking_cache(cache_key,data_json,provider,fetched_at,expires_at) VALUES(?,?,?,?,?)
		ON CONFLICT(cache_key) DO UPDATE SET data_json=excluded.data_json,provider=excluded.provider,fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		key, string(data), provider, fmtTime(now), fmtTime(expires))
	return err
}

func (s *Store) GetRanking(ctx context.Context, key string) ([]byte, time.Time, time.Time, bool, error) {
	var data string
	var fetched, expires timeColumn
	err := s.DB.QueryRowContext(ctx, `SELECT data_json,fetched_at,expires_at FROM ranking_cache WHERE cache_key=?`, key).Scan(&data, &fetched, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, time.Time{}, false, err
	}
	return []byte(data), parseTime(fetched), parseTime(expires), true, nil
}

func (s *Store) RecordInstrumentView(ctx context.Context, userID, instrumentID string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO instrument_views(user_id,instrument_id,viewed_at) VALUES(?,?,?)
		ON CONFLICT(user_id,instrument_id) DO UPDATE SET viewed_at=excluded.viewed_at`, userID, instrumentID, s.nowString())
	return err
}

func (s *Store) AddWatch(ctx context.Context, userID, instrumentID string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO watchlist(user_id,instrument_id,added_at) VALUES(?,?,?)`, userID, instrumentID, s.nowString())
	return err
}

func (s *Store) RemoveWatch(ctx context.Context, userID, instrumentID string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM watchlist WHERE user_id=? AND instrument_id=?`, userID, instrumentID)
	return err
}

func (s *Store) Watchlist(ctx context.Context, userID string) ([]Instrument, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT i.id,i.market,i.exchange,i.local_symbol,i.provider_symbol,i.name,i.currency,i.quote_type,i.lot_size,i.active,i.updated_at,i.name_en,i.segment,i.sector
		FROM watchlist w JOIN instruments i ON i.id=w.instrument_id WHERE w.user_id=? ORDER BY w.added_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instrument{}
	for rows.Next() {
		var in Instrument
		if err := scanInstrument(rows, &in); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// SubscriptionSelection returns a bounded page of instruments that need a live
// quote. Orders, positions and alerts are always prioritized. Watchlists and
// recent views rotate across calls so a set larger than the page cannot
// permanently starve later entries.
func (s *Store) SubscriptionSelection(ctx context.Context, limit int) (ids []string, overcapacity bool, total int, err error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT instrument_id, MIN(priority) AS p FROM (
		SELECT instrument_id, 0 AS priority FROM orders WHERE status IN ('PENDING','ACTIVE')
		UNION ALL SELECT instrument_id, 1 FROM margin_positions WHERE status='OPEN'
		UNION ALL SELECT instrument_id, 1 FROM holdings WHERE quantity<>'0'
		UNION ALL SELECT instrument_id, 2 FROM alerts WHERE enabled=1
		UNION ALL SELECT instrument_id, 3 FROM watchlist
		UNION ALL SELECT instrument_id, 4 FROM instrument_views WHERE viewed_at>?
	) GROUP BY instrument_id ORDER BY p, instrument_id`, fmtTime(s.now().Add(-24*time.Hour)))
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	type candidate struct {
		id       string
		priority int
	}
	all := []candidate{}
	for rows.Next() {
		var id string
		var p int
		if err := rows.Scan(&id, &p); err != nil {
			return nil, false, 0, err
		}
		all = append(all, candidate{id, p})
	}
	if err := rows.Err(); err != nil {
		return nil, false, 0, err
	}
	total = len(all)
	priority := []string{}
	rotating := []string{}
	for _, c := range all {
		if c.priority <= 2 {
			priority = append(priority, c.id)
		} else {
			rotating = append(rotating, c.id)
		}
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	s.subOver = false
	out := []string{}
	for _, id := range priority {
		if len(out) >= limit {
			s.subOver = true
			break
		}
		out = append(out, id)
	}
	if len(priority) > limit {
		s.subOver = true
		start := s.subPriorityOffset % len(priority)
		out = out[:0]
		for i := 0; i < limit; i++ {
			out = append(out, priority[(start+i)%len(priority)])
		}
		s.subPriorityOffset = (start + limit) % len(priority)
		overcapacity = true
		return out, overcapacity, total, nil
	}
	overcapacity = s.subOver
	if len(out) < limit && len(rotating) > 0 {
		slots := limit - len(out)
		start := s.subOffset % len(rotating)
		for i := 0; i < slots && i < len(rotating); i++ {
			out = append(out, rotating[(start+i)%len(rotating)])
		}
		s.subOffset = (start + slots) % len(rotating)
	}
	return out, overcapacity, total, nil
}

func (s *Store) SubscriptionOvercapacity() bool {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return s.subOver
}

func (s *Store) InstrumentsByIDs(ctx context.Context, ids []string) (map[string]Instrument, error) {
	out := map[string]Instrument{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+instrumentCols+`
		FROM instruments WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var in Instrument
		if err := scanInstrument(rows, &in); err != nil {
			return nil, err
		}
		out[in.ID] = in
	}
	return out, rows.Err()
}
