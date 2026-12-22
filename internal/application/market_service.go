package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Capabilities struct {
	RuleSet        rules.RuleSet             `json:"ruleSet"`
	Markets        []string                  `json:"markets"`
	Modes          []string                  `json:"modes"`
	Currencies     []string                  `json:"currencies"`
	OrderTypes     []string                  `json:"orderTypes"`
	Products       []string                  `json:"products"`
	ChartIntervals []string                  `json:"chartIntervals"`
	ChartRanges    []string                  `json:"chartRanges"`
	Provider       marketprovider.Capability `json:"provider"`
	Replay         bool                      `json:"replay"`
	EmailDelivery  bool                      `json:"emailDelivery"`
	RecoveryCode   bool                      `json:"recoveryCode"`
}

func (s *Service) Capabilities(ctx context.Context) Capabilities {
	cap := marketprovider.Capability{Provider: "unavailable"}
	if s.Collector != nil {
		hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if c, err := s.Collector.Health(hctx); err == nil {
			cap = c
		}
		cancel()
	}
	return Capabilities{RuleSet: s.Rules, Markets: []string{"JP", "US"}, Modes: []string{"EASY", "FULL"},
		Currencies: []string{"JPY", "USD"}, OrderTypes: []string{"MARKET", "LIMIT", "STOP", "OCO", "BRACKET"},
		Products: []string{"CASH", "MARGIN"}, ChartIntervals: []string{"1m", "5m", "15m", "30m", "60m", "1d", "1wk"},
		ChartRanges: []string{"1d", "5d", "1mo", "3mo", "6mo", "1y", "2y", "5y", "max"}, Provider: cap}
}

var supportedExchanges = map[rules.Market]map[string]bool{
	rules.JP: map[string]bool{"JPX": true, "TYO": true, "OSA": true},
	rules.US: map[string]bool{"NYQ": true, "NMS": true, "NGM": true, "NCM": true, "ASE": true, "AMEX": true,
		"PCX": true, "BTS": true, "NYSE": true, "NASDAQ": true, "NYSEAMERICAN": true},
}

// supportedListing is the product boundary: JP/US common stock only. Foreign
// listings and ETFs are excluded from new search/ranking instruments, while
// existing instruments and their history remain untouched.
func supportedListing(market rules.Market, exchange, quoteType string) bool {
	if !market.Valid() || !strings.EqualFold(quoteType, "EQUITY") {
		return false
	}
	return supportedExchange(market, exchange)
}

func supportedExchange(market rules.Market, exchange string) bool {
	return supportedExchanges[market][strings.ToUpper(strings.TrimSpace(exchange))]
}

func listingCurrency(market rules.Market, currency string) bool {
	return (market == rules.JP && currency == "JPY") || (market == rules.US && currency == "USD")
}

func marketID(market rules.Market, symbol string) string {
	local := strings.TrimSuffix(symbol, ".T")
	if market == rules.JP {
		return "JP:" + strings.ToUpper(local)
	}
	return "US:" + strings.ToUpper(local)
}

// errUnsupportedListing marks provider rows this app deliberately leaves out.
var errUnsupportedListing = errors.New("unsupported listing")

func (s *Service) upsertProviderInstrument(ctx context.Context, pi marketprovider.ProviderInstrument) (storage.Instrument, error) {
	if pi.Symbol == "" {
		return storage.Instrument{}, fmt.Errorf("%w: empty provider symbol", errUnsupportedListing)
	}
	mk := rules.Market(pi.Market)
	if !mk.Valid() {
		return storage.Instrument{}, fmt.Errorf("%w: market %s", errUnsupportedListing, pi.Market)
	}
	if !supportedListing(mk, pi.Exchange, pi.QuoteType) || !listingCurrency(mk, pi.Currency) {
		return storage.Instrument{}, errUnsupportedListing
	}
	local := strings.TrimSuffix(pi.Symbol, ".T")
	ccy := money.Currency(pi.Currency)
	lot := decimal.NewFromInt(1)
	if mk == rules.JP {
		lot = decimal.NewFromInt(100)
	}
	name := strings.TrimSpace(pi.Name)
	if name == "" {
		name = local
	}
	return s.Store.UpsertInstrument(ctx, storage.Instrument{ID: marketID(mk, pi.Symbol), Market: mk, Exchange: pi.Exchange, LocalSymbol: local,
		ProviderSymbol: pi.Symbol, Name: name, Currency: ccy, QuoteType: pi.QuoteType, LotSize: lot, Active: true})
}

func (s *Service) Search(ctx context.Context, userID, query string, market rules.Market) ([]storage.Instrument, string, error) {
	query = strings.TrimSpace(storage.NormalizeWidth(query))
	if len(query) < 1 {
		return []storage.Instrument{}, "", nil
	}
	local, err := s.Store.SearchInstruments(ctx, query, market, 20)
	if err != nil {
		return nil, "", err
	}
	if len(local) >= 8 || s.Collector == nil {
		return local, "", nil
	}
	results, perr := s.Collector.Search(ctx, query, market)
	warn := ""
	if perr != nil {
		warn = "provider search failed: " + perr.Error()
		if len(local) > 0 {
			return local, warn, nil
		}
		return nil, warn, storage.Err("PROVIDER_UNAVAILABLE", "銘柄検索を取得できませんでした", 503)
	}
	seen := map[string]bool{}
	for _, l := range local {
		seen[l.ID] = true
	}
	for _, pi := range results {
		in, err := s.upsertProviderInstrument(ctx, pi)
		if err != nil && !errors.Is(err, errUnsupportedListing) {
			slog.Warn("store searched instrument", "symbol", pi.Symbol, "error", err)
		}
		if err == nil && !seen[in.ID] {
			local = append(local, in)
			seen[in.ID] = true
		}
	}
	q := strings.ToLower(strings.TrimSpace(query))
	score := func(in storage.Instrument) int {
		sym := strings.ToLower(in.LocalSymbol)
		name := strings.ToLower(in.Name)
		alias := strings.ToLower(in.NameEN)
		switch {
		case sym == q:
			return 1000
		case name == q || alias == q:
			return 900
		case strings.HasPrefix(sym, q):
			return 850
		case strings.HasPrefix(name, q) || strings.HasPrefix(alias, q):
			return 700
		case strings.Contains(name, q) || strings.Contains(alias, q):
			return 500
		case strings.Contains(strings.ToLower(in.ProviderSymbol), q):
			return 400
		default:
			return 100
		}
	}
	sort.SliceStable(local, func(i, j int) bool {
		if local[i].Active != local[j].Active {
			return local[i].Active
		}
		si, sj := score(local[i]), score(local[j])
		if si != sj {
			return si > sj
		}
		if len(local[i].Name) != len(local[j].Name) {
			return len(local[i].Name) < len(local[j].Name)
		}
		return local[i].Name < local[j].Name
	})
	return local, warn, nil
}

func (s *Service) InstrumentDetail(ctx context.Context, userID, instrumentID string) (map[string]any, error) {
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return nil, err
	}
	_ = s.Store.RecordInstrumentView(ctx, userID, instrumentID)
	q, qerr := s.Store.Quote(ctx, instrumentID)
	if errors.Is(qerr, storage.ErrNotFound) && s.Collector != nil && in.ProviderSymbol != "" {
		// First view: fetch synchronously so the detail screen does not invent a
		// price. This is provider-bound, not an artificial delay.
		resp, cerr := s.Collector.Quotes(ctx, []string{in.ProviderSymbol})
		if cerr == nil {
			if err := s.ingestQuoteResponse(ctx, resp, false); err != nil {
				return nil, err
			}
			q, qerr = s.Store.Quote(ctx, instrumentID)
		}
	}
	if qerr != nil && !errors.Is(qerr, storage.ErrNotFound) {
		return nil, qerr
	}
	out := map[string]any{"instrument": in}
	if qerr == nil {
		out["quote"] = q
	} else {
		out["quote"] = nil
		out["quoteStatus"] = "UNAVAILABLE"
	}
	_, _, _, hasCompany, _ := s.Store.GetCompany(ctx, instrumentID)
	out["companyCached"] = hasCompany
	return out, nil
}

func (s *Service) RefreshQuote(ctx context.Context, instrumentID string) (storage.Quote, error) {
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return storage.Quote{}, err
	}
	if s.Collector == nil || in.ProviderSymbol == "" {
		return storage.Quote{}, storage.Err("PROVIDER_UNAVAILABLE", "価格の取得元が設定されていません", 503)
	}
	resp, err := s.Collector.Quotes(ctx, []string{in.ProviderSymbol})
	if err != nil {
		return storage.Quote{}, storage.Err("PROVIDER_UNAVAILABLE", "価格を取得できませんでした", 503)
	}
	// A provider-level HTTP success may contain only per-symbol errors.
	// Keep the cached quote available to readers, but fail this refresh.
	for _, pq := range resp.Quotes {
		if pq.Symbol != in.ProviderSymbol || quoteMatchesListing(pq, in) != nil {
			continue
		}
		mt, _ := time.Parse(time.RFC3339Nano, pq.MarketTime)
		if _, err := marketprovider.ValidateQuote(pq); err != nil || mt.After(s.now().Add(storage.MaxQuoteClockSkew)) {
			continue
		}
		if err := s.ingestQuoteResponse(ctx, resp, true); err != nil {
			return storage.Quote{}, err
		}
		return s.Store.Quote(ctx, instrumentID)
	}
	return storage.Quote{}, storage.Err("QUOTE_UNAVAILABLE", "価格を取得できませんでした", 503)
}

// ingestQuoteResponse validates all quotes, stores observations, then invokes
// order/alert evaluation. Invalid provider data never reaches the ledger. A
// failure on one quote does not hold back the others.
func (s *Service) ingestQuoteResponse(ctx context.Context, resp marketprovider.QuoteResponse, evaluate bool) error {
	var errs []error
	for _, pq := range resp.Quotes {
		if err := s.ingestQuote(ctx, pq, evaluate); err != nil {
			errs = append(errs, fmt.Errorf("quote %s: %w", pq.Symbol, err))
		}
	}
	return errors.Join(errs...)
}

// ignoreQuote logs why a provider quote is refused. A refusal repeats on every
// poll, so it is logged again only when the reason changes or after a good quote.
func (s *Service) ignoreQuote(symbol string, reason error) {
	if previous, _ := s.ignoredQuotes.Swap(symbol, reason.Error()); previous != reason.Error() {
		slog.Warn("provider quote ignored", "symbol", symbol, "error", reason)
	}
}

// quoteMatchesListing checks that a quote is certain to be for this listing: a
// price in another or an unknown currency must never be traded on.
func quoteMatchesListing(pq marketprovider.ProviderQuote, in storage.Instrument) error {
	if pq.Market != string(in.Market) || pq.Currency != string(in.Currency) {
		return fmt.Errorf("market %q and currency %q do not match %s %s", pq.Market, pq.Currency, in.Market, in.Currency)
	}
	return nil
}

func (s *Service) ingestQuote(ctx context.Context, pq marketprovider.ProviderQuote, evaluate bool) error {
	numbers, err := marketprovider.ValidateQuote(pq)
	if err != nil {
		s.ignoreQuote(pq.Symbol, err)
		return nil
	}
	marketTime, err := time.Parse(time.RFC3339, pq.MarketTime)
	if err != nil {
		return err
	}
	if pq.Symbol == "USDJPY=X" || pq.Symbol == "JPY=X" {
		const id = "FX:USDJPY"
		accepted, err := s.Store.SetFXOrdered(ctx, numbers.Price, marketTime.Format(time.RFC3339Nano), pq.Source)
		if err != nil || !accepted {
			return err
		}
		s.ignoredQuotes.Delete(pq.Symbol)
		_ = s.Store.RecordLatency(ctx, id, pq.Source, "poll", marketTime, s.now(), s.now())
		s.PublishPublic("quote", map[string]any{"instrumentId": id, "price": pq.Price, "currency": "JPY",
			"marketTime": pq.MarketTime, "source": pq.Source, "priceBasis": "TRADED", "marketState": "OPEN", "stale": storage.FXQuoteStale(s.now(), marketTime)})
		return nil
	}
	in, err := s.Store.InstrumentByProvider(ctx, pq.Symbol)
	if errors.Is(err, storage.ErrNotFound) {
		// Quotes for an unknown instrument are not stored: an order must
		// first resolve a broad-market instrument through search/rankings.
		return nil
	}
	if err != nil {
		return err
	}
	if err := quoteMatchesListing(pq, in); err != nil {
		s.ignoreQuote(pq.Symbol, err)
		return nil
	}
	s.ignoredQuotes.Delete(pq.Symbol)
	q := storage.Quote{InstrumentID: in.ID, Price: numbers.Price, PreviousClose: numbers.PreviousClose, DayHigh: numbers.DayHigh, DayLow: numbers.DayLow, Volume: numbers.Volume,
		Currency: in.Currency, MarketTime: marketTime, ProviderTime: marketTime, ReceivedAt: s.now(), Source: pq.Source,
		PriceBasis: pq.PriceBasis, MarketState: pq.MarketState, Stale: pq.Stale}
	if q.PriceBasis == "" {
		q.PriceBasis = "TRADED"
	}
	accepted, err := s.Store.UpsertQuoteOrdered(ctx, q, mustJSON(pq))
	if err != nil || !accepted {
		// A price older than the stream's is history, not the latest one.
		return err
	}
	_ = s.Store.RecordLatency(ctx, in.ID, pq.Source, "poll", q.MarketTime, q.ReceivedAt, s.now())
	s.PublishPublic("quote", map[string]any{"instrumentId": in.ID, "symbol": in.LocalSymbol, "price": pq.Price,
		"previousClose": pq.PreviousClose, "currency": in.Currency, "marketTime": pq.MarketTime, "receivedAt": q.ReceivedAt.Format(time.RFC3339Nano),
		"source": pq.Source, "priceBasis": q.PriceBasis, "marketState": pq.MarketState, "stale": pq.Stale})
	if !evaluate {
		return nil
	}
	return s.EvaluateQuote(ctx, in.ID, q)
}

// RefreshSubscriptions is the adaptive bounded fallback when the provider
// stream is not proven. It fetches only holdings, open orders, alerts,
// watchlists and recently viewed symbols.
func (s *Service) RefreshSubscriptions(ctx context.Context) (int, error) {
	if s.Collector == nil {
		return 0, errors.New("collector not configured")
	}
	ids, over, subTotal, err := s.Store.SubscriptionSelection(ctx, 200)
	if err != nil {
		return 0, err
	}
	if over {
		slog.Warn("subscription overcapacity", "priority_subscriptions", len(ids), "total", subTotal)
	}
	instruments, err := s.Store.InstrumentsByIDs(ctx, ids)
	if err != nil {
		return 0, err
	}
	symbols := []string{"USDJPY=X"}
	for _, id := range ids {
		if in, ok := instruments[id]; ok && in.ProviderSymbol != "" {
			symbols = append(symbols, in.ProviderSymbol)
		}
	}
	// The collector bounds each request to 60 symbols. Chunk so active
	// subscriptions do not become a hard provider failure.
	total := 0
	var errs []error
	for start := 0; start < len(symbols); start += 50 {
		end := start + 50
		if end > len(symbols) {
			end = len(symbols)
		}
		resp, err := s.Collector.Quotes(ctx, symbols[start:end])
		if err != nil {
			return total, errors.Join(append(errs, err)...)
		}
		if len(resp.Errors) > 0 {
			slog.Warn("quotes unavailable", "count", len(resp.Errors), "first", resp.Errors[0])
		}
		if err := s.ingestQuoteResponse(ctx, resp, true); err != nil {
			errs = append(errs, err)
		}
		total += len(resp.Quotes)
	}
	return total, errors.Join(errs...)
}

// cached decodes a stored provider response. An unreadable row counts as a miss
// so that it is refetched instead of being shown as empty data.
func cached[T any](data []byte, ok bool, what, key string) (T, bool) {
	var v T
	if !ok {
		return v, false
	}
	if err := json.Unmarshal(data, &v); err != nil {
		slog.Warn("unreadable cache entry", "cache", what, "key", key, "error", err)
		var zero T
		return zero, false
	}
	return v, true
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type BarsResult struct {
	InstrumentID string               `json:"instrumentId"`
	Interval     string               `json:"interval"`
	Range        string               `json:"range"`
	Adjusted     bool                 `json:"adjusted"`
	PriceBasis   string               `json:"priceBasis"`
	Currency     string               `json:"currency"`
	Provider     string               `json:"provider"`
	FetchedAt    time.Time            `json:"fetchedAt"`
	Bars         []marketprovider.Bar `json:"bars"`
	Stale        bool                 `json:"stale"`
	Warning      string               `json:"warning,omitempty"`
	Quarantined  int                  `json:"quarantined"`
}

var allowedRanges = map[string]bool{"1d": true, "5d": true, "1mo": true, "3mo": true, "6mo": true, "1y": true, "2y": true, "5y": true, "10y": true, "ytd": true, "max": true}
var allowedIntervals = map[string]bool{"1m": true, "2m": true, "5m": true, "15m": true, "30m": true, "60m": true, "90m": true, "1d": true, "5d": true, "1wk": true, "1mo": true, "3mo": true}

func (s *Service) Bars(ctx context.Context, instrumentID, interval, rng string, adjusted bool) (BarsResult, error) {
	if !allowedRanges[rng] {
		return BarsResult{}, storage.Err("VALIDATION", "unsupported chart range", 400)
	}
	if !allowedIntervals[interval] {
		return BarsResult{}, storage.Err("VALIDATION", "unsupported chart interval", 400)
	}
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return BarsResult{}, err
	}
	data, basis, fetched, expires, ok, err := s.Store.GetBars(ctx, instrumentID, interval, rng, adjusted)
	if err != nil {
		return BarsResult{}, err
	}
	resp, ok := cached[marketprovider.BarsResponse](data, ok, "bars", instrumentID)
	if ok && expires.After(s.now()) {
		return BarsResult{InstrumentID: instrumentID, Interval: interval, Range: rng, Adjusted: adjusted, PriceBasis: basis,
			Currency: resp.Currency, Provider: resp.Provider, FetchedAt: fetched, Bars: resp.Bars, Quarantined: resp.Quarantined}, nil
	}
	if s.Collector == nil || in.ProviderSymbol == "" {
		if ok {
			return BarsResult{InstrumentID: instrumentID, Interval: interval, Range: rng, Adjusted: adjusted, PriceBasis: basis,
				Currency: resp.Currency, Provider: resp.Provider, FetchedAt: fetched, Bars: resp.Bars, Stale: true,
				Warning: "保存済みのチャートを表示中"}, nil
		}
		return BarsResult{}, storage.Err("PROVIDER_UNAVAILABLE", "チャートを取得できませんでした", 503)
	}
	raw, err := s.Collector.Bars(ctx, in.ProviderSymbol, interval, rng, adjusted)
	if err != nil || len(raw.Errors) > 0 {
		if ok {
			return BarsResult{InstrumentID: instrumentID, Interval: interval, Range: rng, Adjusted: adjusted, PriceBasis: basis,
				Currency: resp.Currency, Provider: resp.Provider, FetchedAt: fetched, Bars: resp.Bars, Stale: true,
				Warning: "保存済みのチャートを表示中"}, nil
		}
		if err != nil {
			return BarsResult{}, storage.Err("PROVIDER_UNAVAILABLE", "チャートを取得できませんでした", 503)
		}
		return BarsResult{}, storage.Err("PROVIDER_NO_DATA", "チャートデータがありません", 503)
	}
	valid, verr := marketprovider.ValidateBars(raw)
	if verr != nil {
		return BarsResult{}, storage.Err("PROVIDER_INVALID_DATA", "取得した価格系列を検証できませんでした", 503)
	}
	valid.FetchedAt = s.now().Format(time.RFC3339Nano)
	b, _ := json.Marshal(valid)
	ttl := 5 * time.Minute
	if interval == "1m" || interval == "2m" || interval == "5m" {
		ttl = 30 * time.Second
	}
	if err := s.Store.SaveBars(ctx, instrumentID, interval, rng, adjusted, valid.PriceBasis, b, valid.Provider, s.now().Add(ttl)); err != nil {
		return BarsResult{}, err
	}
	return BarsResult{InstrumentID: instrumentID, Interval: interval, Range: rng, Adjusted: adjusted, PriceBasis: valid.PriceBasis,
		Currency: valid.Currency, Provider: valid.Provider, FetchedAt: s.now(), Bars: valid.Bars, Quarantined: valid.Quarantined}, nil
}

func (s *Service) Company(ctx context.Context, instrumentID string) (map[string]any, error) {
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return nil, err
	}
	data, fetched, expires, ok, err := s.Store.GetCompany(ctx, instrumentID)
	if err != nil {
		return nil, err
	}
	obj, ok := cached[map[string]any](data, ok, "company", instrumentID)
	ok = ok && obj != nil
	if ok && expires.After(s.now()) {
		obj["cacheFetchedAt"] = fetched
		return obj, nil
	}
	if s.Collector == nil || in.ProviderSymbol == "" {
		if ok {
			obj["stale"] = true
			obj["warning"] = "保存済みの企業情報です。取得元に接続できません。"
			return obj, nil
		}
		return map[string]any{"available": false, "warning": "企業情報を取得できません。"}, nil
	}
	raw, err := s.Collector.Company(ctx, in.ProviderSymbol)
	if err != nil || len(raw.Errors) > 0 || !raw.Available {
		if ok {
			obj["stale"] = true
			obj["warning"] = "保存済みの企業情報です。取得元で更新できませんでした。"
			return obj, nil
		}
		return map[string]any{"available": false, "warning": "企業情報を取得できません。"}, nil
	}
	b, _ := json.Marshal(raw)
	if err := s.Store.SaveCompany(ctx, instrumentID, b, raw.Provider, s.now().Add(24*time.Hour)); err != nil {
		slog.Warn("cache company", "instrument", instrumentID, "error", err)
	}
	out := map[string]any{"available": true, "symbol": raw.Symbol, "data": raw.Data, "provider": raw.Provider, "fetchedAt": raw.FetchedAt, "stale": false}
	return out, nil
}

func (s *Service) InstrumentEvents(ctx context.Context, instrumentID string) (map[string]any, error) {
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return nil, err
	}
	if s.Collector == nil || in.ProviderSymbol == "" {
		return map[string]any{"earnings": []any{}, "dividends": []any{}, "warning": "予定データを取得できません。"}, nil
	}
	raw, err := s.Collector.Events(ctx, in.ProviderSymbol)
	if err != nil || len(raw.Errors) > 0 {
		slog.Warn("instrument events", "instrument", instrumentID, "error", err, "provider", raw.Errors)
	}
	if err != nil || (len(raw.Errors) > 0 && len(raw.Earnings) == 0 && len(raw.Dividends) == 0) {
		return map[string]any{"earnings": []any{}, "dividends": []any{}, "warning": "予定データを取得できません。"}, nil
	}
	out := map[string]any{"earnings": raw.Earnings, "dividends": raw.Dividends, "provider": raw.Provider, "fetchedAt": raw.FetchedAt,
		"note": "配当の支払日・入金を確認できない場合は予定のみ表示し、現金は生成しません。"}
	return out, nil
}

type RankingResult struct {
	Market    string           `json:"market"`
	Preset    string           `json:"preset"`
	Universe  string           `json:"universe"`
	Provider  string           `json:"provider"`
	FetchedAt string           `json:"fetchedAt"`
	AsOf      string           `json:"asOf"`
	Total     int              `json:"total"`
	Items     []map[string]any `json:"items"`
	Stale     bool             `json:"stale"`
	Warning   string           `json:"warning,omitempty"`
}

func (s *Service) Rankings(ctx context.Context, market rules.Market, preset, sort string, minPrice, maxPrice, minChange, maxChange, minVolume decimal.Decimal, sector string, limit int) (RankingResult, error) {
	if market != rules.JP && market != rules.US {
		return RankingResult{}, storage.Err("VALIDATION", "market must be JP or US", 400)
	}
	if preset == "" {
		preset = "gainers"
	}
	if preset != "gainers" && preset != "losers" && preset != "volume" && preset != "active" && preset != "custom" {
		return RankingResult{}, storage.Err("VALIDATION", "unsupported preset", 400)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 250 {
		limit = 250
	}
	key := fmt.Sprintf("rank:%s:%s:%s:%s:%s:%s:%s:%s:%s:%d", market, preset, sort, minPrice, maxPrice, minChange, maxChange, minVolume, sector, limit)
	data, fetched, expires, ok, err := s.Store.GetRanking(ctx, key)
	if err != nil {
		return RankingResult{}, err
	}
	stored, ok := cached[marketprovider.RankingResponse](data, ok, "ranking", key)
	if ok && expires.After(s.now()) {
		return s.rankingResult(ctx, stored, fetched, false, ""), nil
	}
	if s.Collector == nil {
		if ok {
			return s.rankingResult(ctx, stored, fetched, true, "保存済みランキングです。取得元に接続できません。"), nil
		}
		return RankingResult{}, storage.Err("PROVIDER_UNAVAILABLE", "ランキングを取得できませんでした", 503)
	}
	raw, rerr := s.Collector.Rankings(ctx, marketprovider.RankingQuery{Market: market, Preset: preset, MinPrice: minPrice, MaxPrice: maxPrice,
		MinChange: minChange, MaxChange: maxChange, MinVolume: minVolume, Sector: sector, Sort: sort, Limit: limit})
	if rerr != nil || len(raw.Items) == 0 {
		slog.Warn("rankings unavailable", "market", market, "error", rerr, "provider", raw.Errors)
		if ok {
			warn := "保存済みランキングです。"
			if rerr != nil {
				warn += " " + rerr.Error()
			}
			return s.rankingResult(ctx, stored, fetched, true, warn), nil
		}
		return RankingResult{}, storage.Err("PROVIDER_UNAVAILABLE", "ランキングを取得できませんでした", 503)
	}
	// Persist broad instrument metadata from the ranking universe.
	for _, it := range raw.Items {
		if it.Market != string(market) {
			continue
		}
		pi := marketprovider.ProviderInstrument{Symbol: it.Symbol, Market: string(market), Exchange: it.Exchange, Name: it.Name,
			Currency: it.Currency, QuoteType: it.QuoteType, Provider: raw.Provider}
		if _, err := s.upsertProviderInstrument(ctx, pi); err != nil && !errors.Is(err, errUnsupportedListing) {
			slog.Warn("store ranked instrument", "symbol", it.Symbol, "error", err)
		}
	}
	b, _ := json.Marshal(raw)
	if err := s.Store.SaveRanking(ctx, key, b, raw.Provider, s.now().Add(time.Minute)); err != nil {
		slog.Warn("cache ranking", "key", key, "error", err)
	}
	return s.rankingResult(ctx, raw, s.now(), false, ""), nil
}

func (s *Service) rankingResult(ctx context.Context, raw marketprovider.RankingResponse, fetched time.Time, stale bool, warning string) RankingResult {
	out := RankingResult{Market: raw.Market, Preset: raw.Preset, Universe: raw.Universe, Provider: raw.Provider, FetchedAt: raw.FetchedAt,
		AsOf: raw.AsOf, Total: raw.Total, Stale: stale, Warning: warning, Items: []map[string]any{}}
	ids := make([]string, 0, len(raw.Items))
	for _, it := range raw.Items {
		ids = append(ids, marketID(rules.Market(it.Market), it.Symbol))
	}
	// Show the stored (Japanese, for JP listings) name instead of the
	// provider's English one.
	known, err := s.Store.InstrumentsByIDs(ctx, ids)
	if err != nil {
		slog.Warn("ranking names", "error", err)
	}
	for _, it := range raw.Items {
		mk := rules.Market(it.Market)
		if it.Market != raw.Market || !supportedListing(mk, it.Exchange, it.QuoteType) || !listingCurrency(mk, it.Currency) {
			continue
		}
		id := marketID(mk, it.Symbol)
		name, segment, sector := it.Name, "", ""
		if in, ok := known[id]; ok && in.Name != "" {
			name, segment, sector = in.Name, in.Segment, in.Sector
		}
		out.Items = append(out.Items, map[string]any{
			"instrumentId": id, "symbol": strings.TrimSuffix(it.Symbol, ".T"), "market": it.Market, "name": name,
			"exchange": it.Exchange, "currency": it.Currency, "quoteType": it.QuoteType, "price": it.Price,
			"changePercent": it.ChangePercent, "volume": it.Volume, "marketCap": it.MarketCap, "marketTime": it.MarketTime,
			"segment": segment, "sector": sector,
		})
	}
	return out
}

func (s *Service) Watchlist(ctx context.Context, userID string) ([]map[string]any, error) {
	items, err := s.Store.Watchlist(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, i := range items {
		ids = append(ids, i.ID)
	}
	qs, err := s.Store.Quotes(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, in := range items {
		row := map[string]any{"instrument": in}
		if q, ok := qs[in.ID]; ok {
			row["quote"] = q
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *Service) AddWatch(ctx context.Context, userID, instrumentID string) error {
	if _, err := s.instrument(ctx, instrumentID); err != nil {
		return err
	}
	return s.Store.AddWatch(ctx, userID, instrumentID)
}

func (s *Service) RemoveWatch(ctx context.Context, userID, instrumentID string) error {
	return s.Store.RemoveWatch(ctx, userID, instrumentID)
}
