// Package marketprovider talks to the isolated Python/yfinance collector.
// It validates and normalizes every externally sourced value before returning
// it to the application. It never substitutes fixtures for a failed request.
package marketprovider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: 25 * time.Second}}
}

type ProviderInstrument struct {
	Symbol       string `json:"symbol"`
	Market       string `json:"market"`
	Exchange     string `json:"exchange"`
	Name         string `json:"name"`
	Currency     string `json:"currency"`
	QuoteType    string `json:"quoteType"`
	Provider     string `json:"provider"`
	ProviderVers string `json:"providerVersion"`
}

type ProviderQuote struct {
	Symbol        string `json:"symbol"`
	Market        string `json:"market"`
	Price         string `json:"price"`
	PreviousClose string `json:"previousClose"`
	DayHigh       string `json:"dayHigh"`
	DayLow        string `json:"dayLow"`
	Volume        string `json:"volume"`
	Currency      string `json:"currency"`
	MarketTime    string `json:"marketTime"`
	ProviderTime  string `json:"providerTime"`
	MarketState   string `json:"marketState"`
	PriceBasis    string `json:"priceBasis"`
	Source        string `json:"source"`
	Stale         bool   `json:"stale"`
	Name          string `json:"name"`
	Exchange      string `json:"exchange"`
	QuoteType     string `json:"quoteType"`
}

type QuoteResponse struct {
	Quotes          []ProviderQuote `json:"quotes"`
	Errors          []ProviderError `json:"errors"`
	ProviderVersion string          `json:"providerVersion"`
	FetchedAt       string          `json:"fetchedAt"`
	Capability      Capability      `json:"capability"`
}

type ProviderError struct {
	Symbol  string `json:"symbol"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Capability struct {
	QuoteStream          bool   `json:"quoteStream"`
	StreamAvailable      bool   `json:"streamAvailable"`
	StreamLastDeliveryAt string `json:"streamLastDeliveryAt"`
	StreamDeliveries     int    `json:"streamDeliveries"`
	StreamNote           string `json:"streamNote"`
	History              bool   `json:"history"`
	FX                   bool   `json:"fx"`
	Ranking              bool   `json:"ranking"`
	Company              bool   `json:"company"`
	Events               bool   `json:"events"`
	Provider             string `json:"provider"`
	ProviderVersion      string `json:"providerVersion"`
}

type Bar struct {
	Time     string `json:"t"`
	Open     string `json:"o"`
	High     string `json:"h"`
	Low      string `json:"l"`
	Close    string `json:"c"`
	AdjClose string `json:"adjClose,omitempty"`
	Volume   string `json:"v"`
	Dividend string `json:"dividend,omitempty"`
	Split    string `json:"split,omitempty"`
}

type BarsResponse struct {
	Symbol      string          `json:"symbol"`
	Interval    string          `json:"interval"`
	Range       string          `json:"range"`
	Adjusted    bool            `json:"adjusted"`
	PriceBasis  string          `json:"priceBasis"`
	Currency    string          `json:"currency"`
	Provider    string          `json:"provider"`
	FetchedAt   string          `json:"fetchedAt"`
	Bars        []Bar           `json:"bars"`
	Errors      []ProviderError `json:"errors"`
	Quarantined int             `json:"quarantined"`
	Capability  Capability      `json:"capability"`
}

type CompanyResponse struct {
	Symbol    string          `json:"symbol"`
	Data      map[string]any  `json:"data"`
	Provider  string          `json:"provider"`
	FetchedAt string          `json:"fetchedAt"`
	Available bool            `json:"available"`
	Errors    []ProviderError `json:"errors"`
}

type EventsResponse struct {
	Symbol    string           `json:"symbol"`
	Earnings  []map[string]any `json:"earnings"`
	Dividends []map[string]any `json:"dividends"`
	Provider  string           `json:"provider"`
	FetchedAt string           `json:"fetchedAt"`
	Errors    []ProviderError  `json:"errors"`
}

type RankingItem struct {
	Symbol        string `json:"symbol"`
	Market        string `json:"market"`
	Name          string `json:"name"`
	Exchange      string `json:"exchange"`
	Currency      string `json:"currency"`
	QuoteType     string `json:"quoteType"`
	Price         string `json:"price"`
	ChangePercent string `json:"changePercent"`
	Volume        string `json:"volume"`
	MarketCap     string `json:"marketCap"`
	MarketTime    string `json:"marketTime"`
}

type RankingResponse struct {
	Market    string        `json:"market"`
	Preset    string        `json:"preset"`
	Universe  string        `json:"universe"`
	Provider  string        `json:"provider"`
	FetchedAt string        `json:"fetchedAt"`
	AsOf      string        `json:"asOf"`
	Total     int           `json:"total"`
	Items     []RankingItem `json:"items"`
	Note      string        `json:"note"`

	Errors []ProviderError `json:"errors,omitempty"`
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	if c.BaseURL == "" {
		return fmt.Errorf("collector URL is not configured")
	}
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("X-Internal-Token", c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("collector unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("collector status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("collector response decode: %w", err)
	}
	return nil
}

func (c *Client) Health(ctx context.Context) (Capability, error) {
	var out struct {
		OK         bool       `json:"ok"`
		Capability Capability `json:"capability"`
	}
	err := c.do(ctx, http.MethodGet, "/internal/health", nil, nil, &out)
	return out.Capability, err
}

func (c *Client) Search(ctx context.Context, q string, market rules.Market) ([]ProviderInstrument, error) {
	v := url.Values{"q": {q}}
	if market.Valid() {
		v.Set("market", string(market))
	}
	var out struct {
		Results []ProviderInstrument `json:"results"`
		Errors  []ProviderError      `json:"errors"`
	}
	if err := c.do(ctx, http.MethodGet, "/internal/search", v, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 && len(out.Results) == 0 {
		// The collector reports provider failures in a 200 body; "no matches"
		// has no errors.
		return nil, fmt.Errorf("%s: %s", out.Errors[0].Code, out.Errors[0].Message)
	}
	return out.Results, nil
}

func (c *Client) Quotes(ctx context.Context, symbols []string) (QuoteResponse, error) {
	var out QuoteResponse
	if len(symbols) == 0 {
		return out, nil
	}
	v := url.Values{"symbols": {strings.Join(symbols, ",")}}
	err := c.do(ctx, http.MethodGet, "/internal/quotes", v, nil, &out)
	return out, err
}

func (c *Client) Bars(ctx context.Context, symbol, interval, rng string, adjusted bool) (BarsResponse, error) {
	v := url.Values{"symbol": {symbol}, "interval": {interval}, "range": {rng}, "adjusted": {strconv.FormatBool(adjusted)}}
	var out BarsResponse
	err := c.do(ctx, http.MethodGet, "/internal/bars", v, nil, &out)
	return out, err
}

func (c *Client) Company(ctx context.Context, symbol string) (CompanyResponse, error) {
	v := url.Values{"symbol": {symbol}}
	var out CompanyResponse
	err := c.do(ctx, http.MethodGet, "/internal/company", v, nil, &out)
	return out, err
}

func (c *Client) Events(ctx context.Context, symbol string) (EventsResponse, error) {
	v := url.Values{"symbol": {symbol}}
	var out EventsResponse
	err := c.do(ctx, http.MethodGet, "/internal/events", v, nil, &out)
	return out, err
}

type RankingQuery struct {
	Market    rules.Market
	Preset    string
	MinPrice  decimal.Decimal
	MaxPrice  decimal.Decimal
	MinChange decimal.Decimal
	MaxChange decimal.Decimal
	MinVolume decimal.Decimal
	Sector    string
	Sort      string
	Limit     int
}

func (c *Client) Rankings(ctx context.Context, rq RankingQuery) (RankingResponse, error) {
	v := url.Values{"market": {string(rq.Market)}, "preset": {rq.Preset}}
	if rq.MinPrice.IsPositive() {
		v.Set("minPrice", rq.MinPrice.String())
	}
	if rq.MaxPrice.IsPositive() {
		v.Set("maxPrice", rq.MaxPrice.String())
	}
	if !rq.MinChange.IsZero() {
		v.Set("minChange", rq.MinChange.String())
	}
	if !rq.MaxChange.IsZero() {
		v.Set("maxChange", rq.MaxChange.String())
	}
	if rq.MinVolume.IsPositive() {
		v.Set("minVolume", rq.MinVolume.String())
	}
	if rq.Sector != "" {
		v.Set("sector", rq.Sector)
	}
	if rq.Sort != "" {
		v.Set("sort", rq.Sort)
	}
	if rq.Limit > 0 {
		v.Set("limit", strconv.Itoa(rq.Limit))
	}
	var out RankingResponse
	err := c.do(ctx, http.MethodGet, "/internal/rankings", v, nil, &out)
	return out, err
}

// QuoteNumbers are the parsed numbers of a quote that passed ValidateQuote.
type QuoteNumbers struct {
	Price, PreviousClose, DayHigh, DayLow, Volume decimal.Decimal
}

// ValidateQuote rejects malformed provider values before they can become
// order references. A zero/negative price is never accepted as a live quote.
// The other numbers may be missing but not unreadable.
func ValidateQuote(q ProviderQuote) (QuoteNumbers, error) {
	var out QuoteNumbers
	for _, f := range []struct {
		name, text string
		to         *decimal.Decimal
	}{
		{"price", q.Price, &out.Price}, {"previous close", q.PreviousClose, &out.PreviousClose},
		{"day high", q.DayHigh, &out.DayHigh}, {"day low", q.DayLow, &out.DayLow}, {"volume", q.Volume, &out.Volume},
	} {
		d, err := money.ParseNumber(f.text)
		if err != nil {
			return QuoteNumbers{}, fmt.Errorf("%s: %w", f.name, err)
		}
		*f.to = d
	}
	if !out.Price.IsPositive() {
		return QuoteNumbers{}, fmt.Errorf("invalid price")
	}
	if q.Currency != "JPY" && q.Currency != "USD" && q.Symbol != "USDJPY=X" && q.Symbol != "JPY=X" {
		return QuoteNumbers{}, fmt.Errorf("invalid currency %q", q.Currency)
	}
	if _, err := time.Parse(time.RFC3339, q.MarketTime); err != nil {
		return QuoteNumbers{}, fmt.Errorf("invalid market time: %w", err)
	}
	if q.Symbol == "" {
		return QuoteNumbers{}, fmt.Errorf("missing symbol")
	}
	return out, nil
}

func ValidateBars(r BarsResponse) (BarsResponse, error) {
	out := r
	out.Bars = make([]Bar, 0, len(r.Bars))
	for _, b := range r.Bars {
		o, e1 := decimal.NewFromString(b.Open)
		h, e2 := decimal.NewFromString(b.High)
		l, e3 := decimal.NewFromString(b.Low)
		c, e4 := decimal.NewFromString(b.Close)
		v, e5 := decimal.NewFromString(b.Volume)
		_, e6 := time.Parse(time.RFC3339, b.Time)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil {
			out.Quarantined++
			continue
		}
		if !o.IsPositive() || !h.IsPositive() || !l.IsPositive() || !c.IsPositive() || v.IsNegative() {
			out.Quarantined++
			continue
		}
		if h.LessThan(o) || h.LessThan(c) || l.GreaterThan(o) || l.GreaterThan(c) || h.LessThan(l) {
			out.Quarantined++
			continue
		}
		out.Bars = append(out.Bars, b)
	}
	if len(out.Bars) == 0 && len(r.Bars) > 0 {
		return out, fmt.Errorf("all bars failed validation")
	}
	return out, nil
}

type StreamFrame struct {
	Type       string         `json:"type"`
	Symbol     string         `json:"symbol"`
	Data       map[string]any `json:"data"`
	ReceivedAt string         `json:"receivedAt"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
}

// Stream consumes the collector's managed NDJSON stream. It is intentionally
// not started unless the collector proves quoteStream capability; REST polling
// remains the fallback. Callers own reconnect policy for the outer call.
func (c *Client) Stream(ctx context.Context, symbols []string, onFrame func(StreamFrame)) error {
	if c.BaseURL == "" {
		return fmt.Errorf("collector URL is not configured")
	}
	v := url.Values{"symbols": {strings.Join(symbols, ",")}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/internal/stream?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("X-Internal-Token", c.Token)
	}
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("collector stream unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("collector stream status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var frame StreamFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			return fmt.Errorf("stream frame decode: %w", err)
		}
		onFrame(frame)
	}
	return sc.Err()
}

type CorporateActionItem struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	ExDate   string `json:"exDate"`
	PayDate  string `json:"payDate,omitempty"`
	Ratio    string `json:"ratio,omitempty"`
	Amount   string `json:"amount,omitempty"`
	Currency string `json:"currency,omitempty"`
	Source   string `json:"source"`
}

type CorporateActionsResponse struct {
	Symbol    string                `json:"symbol"`
	Actions   []CorporateActionItem `json:"actions"`
	Provider  string                `json:"provider"`
	FetchedAt string                `json:"fetchedAt"`
	Errors    []ProviderError       `json:"errors"`
}

func (c *Client) CorporateActions(ctx context.Context, symbol string) (CorporateActionsResponse, error) {
	v := url.Values{"symbol": {symbol}}
	var out CorporateActionsResponse
	err := c.do(ctx, http.MethodGet, "/internal/corporate-actions", v, nil, &out)
	return out, err
}
