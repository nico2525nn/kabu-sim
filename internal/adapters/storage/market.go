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
	var lot, updated string
	var active int
	if err := row.Scan(&in.ID, &in.Market, &in.Exchange, &in.LocalSymbol, &in.ProviderSymbol, &in.Name, &in.Currency, &in.QuoteType, &lot, &active, &updated,
		&in.NameEN, &in.Segment, &in.Sector); err != nil {
		return err
	}
	in.LotSize, in.LotSizeS, in.Active, in.UpdatedAt = dec(lot), lot, active == 1, parseTime(updated)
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

func (s *Store) Instrument(ctx context.Context, id string) (Instrument, error) {
	var in Instrument
	err := scanInstrument(s.DB.QueryRowContext(ctx, `SELECT `+instrumentCols+` FROM instruments WHERE id=?`, id), &in)
	if errors.Is(err, sql.ErrNoRows) {
		return Instrument{}, ErrNotFound
	}
	return in, err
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
	jpExchanges := `(exchange IN ('JPX','TYO','OSA') OR exchange='')`
	usExchanges := `(exchange IN ('NYQ','NMS','NGM','NCM','ASE','AMEX','PCX','BTS','NYSE','NASDAQ','NYSEAMERICAN') OR exchange='')`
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

// UpsertQuoteOrdered preserves the latest event-time quote. An older market
// timestamp arriving later is recorded as history (for audit/correction
// analysis) but cannot become the latest price or drive execution. Equal
// timestamps remain correctable.
func (s *Store) UpsertQuoteOrdered(ctx context.Context, q Quote, rawJSON string) (bool, error) {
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
	res, err := s.DB.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,previous_close,day_high,day_low,volume,currency,market_time,provider_time,received_at,source,price_basis,market_state,stale,raw_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,previous_close=excluded.previous_close,day_high=excluded.day_high,
		day_low=excluded.day_low,volume=excluded.volume,currency=excluded.currency,market_time=excluded.market_time,provider_time=excluded.provider_time,
		received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,market_state=excluded.market_state,stale=excluded.stale,raw_json=excluded.raw_json
		WHERE julianday(excluded.market_time) >= julianday(quotes.market_time) OR julianday(quotes.market_time)>julianday(?)`,
		q.InstrumentID, decs(q.Price), decs(q.PreviousClose), decs(q.DayHigh), decs(q.DayLow), decs(q.Volume), q.Currency,
		fmtTime(q.MarketTime), fmtTime(q.ProviderTime), fmtTime(q.ReceivedAt), q.Source, q.PriceBasis, q.MarketState, boolInt(q.Stale), rawJSON, fmtTime(future))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	_, err = s.DB.ExecContext(ctx, `INSERT INTO observations(instrument_id,price,currency,market_time,provider_time,received_at,source,price_basis,stale)
		SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM observations WHERE instrument_id=? AND market_time=? AND price=? AND source=?)`,
		q.InstrumentID, decs(q.Price), q.Currency, fmtTime(q.MarketTime), fmtTime(q.ProviderTime), fmtTime(q.ReceivedAt), q.Source, q.PriceBasis, boolInt(q.Stale),
		q.InstrumentID, fmtTime(q.MarketTime), decs(q.Price), q.Source)
	return n > 0, err
}

func scanQuote(row interface{ Scan(...any) error }) (Quote, error) {
	var q Quote
	var price, prev, high, low, vol, mt, pt, rt, source, basis, state string
	var stale int
	err := row.Scan(&q.InstrumentID, &price, &prev, &high, &low, &vol, &q.Currency, &mt, &pt, &rt, &source, &basis, &state, &stale)
	if err != nil {
		return Quote{}, err
	}
	q.Price, q.PreviousClose, q.DayHigh, q.DayLow, q.Volume = dec(price), dec(prev), dec(high), dec(low), dec(vol)
	q.PriceS, q.PreviousCloseS, q.DayHighS, q.DayLowS, q.VolumeS = price, prev, high, low, vol
	q.MarketTime, q.ProviderTime, q.ReceivedAt = parseTime(mt), parseTime(pt), parseTime(rt)
	q.Source, q.PriceBasis, q.MarketState, q.Stale = source, basis, state, stale == 1
	return q, nil
}

var quoteCols = `instrument_id,price,previous_close,day_high,day_low,volume,currency,market_time,provider_time,received_at,source,price_basis,market_state,stale`

func (s *Store) Quote(ctx context.Context, instrumentID string) (Quote, error) {
	q, err := scanQuote(s.DB.QueryRowContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id=?`, instrumentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Quote{}, ErrNotFound
	}
	return q, err
}

func (s *Store) QuotesTx(ctx context.Context, tx *sql.Tx, ids []string) (map[string]Quote, error) {
	out := map[string]Quote{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		q, err := scanQuote(rows)
		if err != nil {
			return nil, err
		}
		out[q.InstrumentID] = q
	}
	return out, rows.Err()
}

func (s *Store) Quotes(ctx context.Context, ids []string) (map[string]Quote, error) {
	out := map[string]Quote{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		q, err := scanQuote(rows)
		if err != nil {
			return nil, err
		}
		out[q.InstrumentID] = q
	}
	return out, rows.Err()
}

func (s *Store) Observations(ctx context.Context, instrumentID string, afterID int64, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,price,currency,market_time,provider_time,received_at,source,price_basis,stale
		FROM observations WHERE instrument_id=? AND id>? ORDER BY id LIMIT ?`, instrumentID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var price, ccy, mt, pt, rt, src, basis string
		var stale int
		if err := rows.Scan(&id, &price, &ccy, &mt, &pt, &rt, &src, &basis, &stale); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "price": price, "currency": ccy, "marketTime": mt, "providerTime": pt, "receivedAt": rt, "source": src, "priceBasis": basis, "stale": stale == 1})
	}
	return out, rows.Err()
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
	var data, basis, fetched, expires string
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
	var data, fetched, expires string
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
	var data, fetched, expires string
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

// SubscriptionIDs returns a bounded page of instruments that need a live
// quote. Orders, positions and alerts are always prioritized. Watchlists and
// recent views rotate across calls so a set larger than the page cannot
// permanently starve later entries.
func (s *Store) SubscriptionIDs(ctx context.Context, limit int) ([]string, error) {
	ids, _, _, err := s.SubscriptionSelection(ctx, limit)
	return ids, err
}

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
