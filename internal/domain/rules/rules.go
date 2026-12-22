// Package rules contains versioned, explicit financial and session policies.
// Values reference Rakuten Securities public terms checked 2026-11-29, but
// kabu-sim is not a broker and several values are synthetic app policies.
// See docs/rules.md for sources, deviations and effective dates.
package rules

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type Market string

const (
	JP Market = "JP"
	US Market = "US"
)

func (m Market) Valid() bool { return m == JP || m == US }

// Exchanges are the provider's codes of the venues this app supports.
var Exchanges = map[Market][]string{
	JP: {"JPX", "TYO", "OSA"},
	US: {"NYQ", "NMS", "NGM", "NCM", "ASE", "AMEX", "PCX", "BTS", "NYSE", "NASDAQ", "NYSEAMERICAN"},
}

// SupportsExchange reports whether the venue belongs to the market.
func (m Market) SupportsExchange(exchange string) bool {
	return slices.Contains(Exchanges[m], strings.ToUpper(strings.TrimSpace(exchange)))
}

type Mode string

const (
	Easy Mode = "EASY"
	Full Mode = "FULL"
)

func (m Mode) Valid() bool { return m == Easy || m == Full }

type Product string

const (
	Cash   Product = "CASH"
	Margin Product = "MARGIN"
)

type Effect string

const (
	Open  Effect = "OPEN"
	Close Effect = "CLOSE"
)

type Fee struct {
	Commission money.Money
	SECFee     money.Money
	FXSpread   money.Money
	Total      money.Money
	Policy     string
}

type FeePolicy struct {
	ID                 string `json:"id"`
	Version            string `json:"version"`
	ReferenceDate      string `json:"referenceDate"`
	JPCashCommission   decimal.Decimal
	USCashRate         decimal.Decimal
	USCashCap          decimal.Decimal
	USCashMin          decimal.Decimal
	USMarginCommission decimal.Decimal
	SECFeeRate         decimal.Decimal
	FXSpreadPerUSD     decimal.Decimal
}

func (p FeePolicy) Commission(market Market, product Product, side string, gross money.Money) money.Money {
	if product == Margin {
		if market == US {
			return money.Money{Amount: gross.Amount.Mul(p.USMarginCommission), Currency: gross.Currency}
		}
		return money.Zero(gross.Currency)
	}
	if market == JP {
		return money.Zero(gross.Currency)
	}
	fee := gross.Amount.Mul(p.USCashRate)
	if fee.GreaterThan(p.USCashCap) {
		fee = p.USCashCap
	}
	if fee.LessThan(p.USCashMin) {
		fee = p.USCashMin
	}
	return money.Money{Amount: fee.Round(4), Currency: gross.Currency}
}

// SECFee applies to US sales, including short opens and long closes.
func (p FeePolicy) SECFee(market Market, side string, gross money.Money) money.Money {
	if market != US || side != "SELL" {
		return money.Zero(gross.Currency)
	}
	return money.Money{Amount: gross.Amount.Mul(p.SECFeeRate).Round(4), Currency: gross.Currency}
}

func (p FeePolicy) Compute(market Market, product Product, side string, gross money.Money) Fee {
	c := p.Commission(market, product, side, gross)
	s := p.SECFee(market, side, gross)
	return Fee{
		Commission: c,
		SECFee:     s,
		FXSpread:   money.Zero(gross.Currency),
		Total:      money.Money{Amount: c.Amount.Add(s.Amount), Currency: gross.Currency},
		Policy:     p.ID + "@" + p.Version,
	}
}

// FXRates returns customer-facing JPY/USD rates with the app's documented
// spread. BuyUSD is used when the customer acquires USD with JPY; SellUSD is
// used when converting USD proceeds into JPY.
func (p FeePolicy) BuyUSD(mid decimal.Decimal) decimal.Decimal { return mid.Add(p.FXSpreadPerUSD) }
func (p FeePolicy) SellUSD(mid decimal.Decimal) decimal.Decimal {
	r := mid.Sub(p.FXSpreadPerUSD)
	if r.IsPositive() {
		return r
	}
	return decimal.Zero
}

type MarginTerms struct {
	InitialRate       decimal.Decimal `json:"initialRate"`
	MaintenanceRate   decimal.Decimal `json:"maintenanceRate"`
	EmergencyRate     decimal.Decimal `json:"emergencyRate"`
	MinimumDepositJPY decimal.Decimal `json:"minimumDepositJpy"`
	BuyInterestAnnual decimal.Decimal `json:"buyInterestAnnual"`
	BorrowFeeAnnual   decimal.Decimal `json:"borrowFeeAnnual"`
	CallBusinessDays  int             `json:"callBusinessDays"`
	CallDeadlineLocal string          `json:"callDeadlineLocal"`
	InterestDayCount  int             `json:"interestDayCount"`
}

type MarketRules struct {
	Market            Market          `json:"market"`
	Timezone          string          `json:"timezone"`
	Currency          money.Currency  `json:"currency"`
	LotSize           decimal.Decimal `json:"lotSize"`
	Sessions          []SessionWindow `json:"sessions"`
	Margin            MarginTerms     `json:"margin"`
	PriceBasisNote    string          `json:"priceBasisNote"`
	FractionalEnabled bool            `json:"fractionalEnabled"`
}

type SessionWindow struct {
	Open  string `json:"open"`  // local HH:MM
	Close string `json:"close"` // local HH:MM
}

type ShortPolicy struct {
	ID                      string          `json:"id"`
	Version                 string          `json:"version"`
	Eligibility             string          `json:"eligibility"`
	EligibleQuoteTypes      []string        `json:"eligibleQuoteTypes"`
	MinPrice                decimal.Decimal `json:"-"`
	BorrowInventorySource   string          `json:"borrowInventorySource"`
	BorrowInventoryVerified bool            `json:"borrowInventoryVerified"`
	Notes                   string          `json:"notes"`
}

type RuleSet struct {
	ID            string                       `json:"id"`
	Version       string                       `json:"version"`
	EffectiveAt   string                       `json:"effectiveAt"`
	ReferenceAt   string                       `json:"referenceAt"`
	Fees          FeePolicy                    `json:"fees"`
	JP            MarketRules                  `json:"jp"`
	US            MarketRules                  `json:"us"`
	Short         ShortPolicy                  `json:"short"`
	Holidays      map[Market][]string          `json:"holidays"`
	HalfDays      map[Market]map[string]string `json:"halfDays"`
	CalendarYears []int                        `json:"calendarYears"`
	Notes         []string                     `json:"notes"`
}

const (
	RuleSetID      = "kabu-sim-rules"
	RuleSetVersion = "2026-11-29.1"
)

var current = RuleSet{
	ID:          RuleSetID,
	Version:     RuleSetVersion,
	EffectiveAt: "2026-11-29T00:00:00Z",
	ReferenceAt: "2026-11-29",
	Fees: FeePolicy{
		ID:                 "rakuten-reference",
		Version:            "2026-11-29",
		ReferenceDate:      "2026-11-29",
		JPCashCommission:   decimal.Zero,
		USCashRate:         decimal.RequireFromString("0.00495"),
		USCashCap:          decimal.NewFromInt(22),
		USCashMin:          decimal.Zero,
		USMarginCommission: decimal.Zero,
		SECFeeRate:         decimal.RequireFromString("0.0000206"),
		FXSpreadPerUSD:     decimal.RequireFromString("0.25"),
	},
	JP: MarketRules{
		Market:   JP,
		Timezone: "Asia/Tokyo",
		Currency: money.JPY,
		LotSize:  decimal.NewFromInt(100),
		Sessions: []SessionWindow{{Open: "09:00", Close: "11:30"}, {Open: "12:30", Close: "15:30"}},
		Margin: MarginTerms{
			InitialRate:       decimal.RequireFromString("0.30"),
			MaintenanceRate:   decimal.RequireFromString("0.20"),
			EmergencyRate:     decimal.RequireFromString("0.10"),
			MinimumDepositJPY: decimal.NewFromInt(300000),
			BuyInterestAnnual: decimal.RequireFromString("0.0280"),
			BorrowFeeAnnual:   decimal.RequireFromString("0.0110"),
			CallBusinessDays:  2,
			CallDeadlineLocal: "15:30",
			InterestDayCount:  365,
		},
		PriceBasisNote:    "Yahoo OHLC is split-adjusted even with auto_adjust=false; live order fills use the unadjusted live quote series.",
		FractionalEnabled: true,
	},
	US: MarketRules{
		Market:   US,
		Timezone: "America/New_York",
		Currency: money.USD,
		LotSize:  decimal.NewFromInt(1),
		Sessions: []SessionWindow{{Open: "09:30", Close: "16:00"}},
		Margin: MarginTerms{
			InitialRate:       decimal.RequireFromString("0.50"),
			MaintenanceRate:   decimal.RequireFromString("0.30"),
			EmergencyRate:     decimal.RequireFromString("0.10"),
			MinimumDepositJPY: decimal.NewFromInt(300000),
			BuyInterestAnnual: decimal.RequireFromString("0.0450"),
			BorrowFeeAnnual:   decimal.RequireFromString("0.0200"),
			CallBusinessDays:  2,
			CallDeadlineLocal: "16:00",
			InterestDayCount:  365,
		},
		PriceBasisNote:    "Yahoo OHLC is split-adjusted even with auto_adjust=false; live order fills use the unadjusted live quote series.",
		FractionalEnabled: true,
	},
	Short: ShortPolicy{ID: "kabu-sim-synthetic-short", Version: "2026-11-29.1",
		Eligibility: "APP_DEFINED_VERIFIED_ORDINARY_EQUITY_OR_ETF", EligibleQuoteTypes: []string{"EQUITY", "ETF"},
		MinPrice: decimal.NewFromInt(1), BorrowInventorySource: "NOT_AVAILABLE_SYNTHETIC_POLICY", BorrowInventoryVerified: false,
		Notes: "No live broker borrow inventory or individual borrow availability is queried. Shorts are a synthetic app policy; the UI must not claim verified lender inventory."},
	HalfDays: map[Market]map[string]string{
		JP: {},
		US: {
			"2026-11-27": "13:00", "2026-12-24": "13:00",
			"2027-11-26": "13:00", "2027-12-23": "13:00",
			"2028-07-03": "13:00", "2028-11-24": "13:00",
		},
	},
	CalendarYears: []int{2026, 2027, 2028},
	Holidays: map[Market][]string{
		JP: {
			"2026-01-01", "2026-01-02", "2026-01-12", "2026-02-11", "2026-02-23",
			"2026-03-20", "2026-04-29", "2026-05-04", "2026-05-05", "2026-05-06",
			"2026-07-20", "2026-08-11", "2026-09-21", "2026-09-22", "2026-09-23",
			"2026-10-12", "2026-11-03", "2026-11-23", "2026-12-31",
			"2027-01-01", "2027-01-11", "2027-02-11", "2027-02-23", "2027-03-22",
			"2027-04-29", "2027-05-03", "2027-05-04", "2027-05-05", "2027-07-19",
			"2027-08-11", "2027-09-20", "2027-09-23", "2027-10-11", "2027-11-03",
			"2027-11-23", "2027-12-31",
			"2028-01-01", "2028-01-10", "2028-02-11", "2028-02-23", "2028-03-20",
			"2028-04-29", "2028-05-03", "2028-05-04", "2028-05-05", "2028-07-17",
			"2028-08-11", "2028-09-18", "2028-09-22", "2028-10-09", "2028-11-03",
			"2028-11-23", "2028-12-31",
		},
		US: {
			"2026-01-01", "2026-01-19", "2026-02-16", "2026-04-03", "2026-05-25",
			"2026-06-19", "2026-07-03", "2026-09-07", "2026-11-26", "2026-12-25",
			"2027-01-01", "2027-01-18", "2027-02-15", "2027-03-26", "2027-05-31",
			"2027-06-18", "2027-07-05", "2027-09-06", "2027-11-25", "2027-12-24",
			"2028-01-17", "2028-02-21", "2028-04-14", "2028-05-29", "2028-06-19",
			"2028-07-04", "2028-09-04", "2028-11-23", "2028-12-25",
		},
	},
	Notes: []string{
		"US maintenance is 30% on the cited Rakuten page (not the US Reg-T 25% minimum).",
		"US margin interest is the normal (non-priority) 4.50% buy rate and 2.00% borrow rate; JP uses 2.80% buy and 1.10% borrow.",
		"Call deadline time for US is an app policy because the cited page states a deadline but not a clock time. JP uses the cited 15:30 two-business-day rule.",
		"Fractional 1e-6 quantity is app-specific to amount-based easy orders; full JP orders use 100-share lots and full US orders use whole shares.",
		"Commission model uses Rakuten zero-commission JP course; US cash uses 0.495% capped at USD 22. US margin commission is USD 0 per cited page.",
		"Holiday lists are versioned app data; half-days and unscheduled closures are not modeled. No market-open/close notification is emitted.",
	},
}

func Current() RuleSet { return current }

func ByMarket(m Market) MarketRules {
	if m == US {
		return current.US
	}
	return current.JP
}

func (r RuleSet) Location(m Market) (*time.Location, error) {
	loc, err := time.LoadLocation(r.ByMarket(m).Timezone)
	if err != nil {
		return nil, fmt.Errorf("load timezone: %w", err)
	}
	return loc, nil
}

func (r RuleSet) ByMarket(m Market) MarketRules {
	if m == US {
		return r.US
	}
	return r.JP
}

func (r RuleSet) HalfDayClose(m Market, localDate time.Time) string {
	if days, ok := r.HalfDays[m]; ok {
		return days[localDate.Format("2006-01-02")]
	}
	return ""
}

func (r RuleSet) IsHoliday(m Market, localDate time.Time) bool {
	key := localDate.Format("2006-01-02")
	for _, h := range r.Holidays[m] {
		if h == key {
			return true
		}
	}
	return false
}

func parseClock(v string) (int, int) {
	var h, m int
	_, _ = fmt.Sscanf(v, "%d:%d", &h, &m)
	return h, m
}

func atClock(t time.Time, clock string) time.Time {
	h, m := parseClock(clock)
	return time.Date(t.Year(), t.Month(), t.Day(), h, m, 0, 0, t.Location())
}

func (r RuleSet) SessionAt(m Market, now time.Time) (open bool, starts time.Time, ends time.Time, reason string) {
	mr := r.ByMarket(m)
	loc, err := r.Location(m)
	if err != nil {
		return false, time.Time{}, time.Time{}, "timezone unavailable"
	}
	local := now.In(loc)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false, time.Time{}, time.Time{}, "weekend"
	}
	if r.IsHoliday(m, local) {
		return false, time.Time{}, time.Time{}, "holiday"
	}
	for _, w := range mr.Sessions {
		closeClock := w.Close
		if hd := r.HalfDayClose(m, local); hd != "" {
			closeClock = hd
		}
		s, e := atClock(local, w.Open), atClock(local, closeClock)
		if !local.Before(s) && local.Before(e) {
			return true, s, e, "half-day"
		}
	}
	return false, time.Time{}, time.Time{}, "outside regular session"
}

// NextOpen returns the next regular-session open at or after now. JP has two
// daily sessions, so a lunch-time query returns the afternoon open, not the
// next day's first open.
func (r RuleSet) NextOpen(m Market, now time.Time) (time.Time, error) {
	loc, err := r.Location(m)
	if err != nil {
		return time.Time{}, err
	}
	local := now.In(loc)
	sessions := r.ByMarket(m).Sessions
	for i := 0; i < 14; i++ {
		day := local.AddDate(0, 0, i)
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday || r.IsHoliday(m, day) {
			continue
		}
		for _, w := range sessions {
			start := atClock(day, w.Open)
			if !start.Before(local) {
				return start.UTC(), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("no session open found within 14 calendar days")
}

func (r RuleSet) sessionCloseClock(m Market, day time.Time) string {
	sessions := r.ByMarket(m).Sessions
	if len(sessions) == 0 {
		return ""
	}
	clock := sessions[len(sessions)-1].Close
	if hd := r.HalfDayClose(m, day); hd != "" {
		clock = hd
	}
	return clock
}

func (r RuleSet) nextTradingDay(m Market, local time.Time) time.Time {
	for i := 1; i < 15; i++ {
		day := local.AddDate(0, 0, i)
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday || r.IsHoliday(m, day) {
			continue
		}
		return day
	}
	return local.AddDate(0, 0, 1)
}

// NextSessionClose returns the close of the session containing now, or of the
// next trading day if now is after today's last close. The close clock is
// recomputed for the target date so a half-day does not leak into a normal
// day (or vice versa).
func (r RuleSet) NextSessionClose(m Market, now time.Time) (time.Time, error) {
	loc, err := r.Location(m)
	if err != nil {
		return time.Time{}, err
	}
	local := now.In(loc)
	if len(r.ByMarket(m).Sessions) == 0 {
		return time.Time{}, fmt.Errorf("no sessions configured")
	}
	if local.Weekday() != time.Saturday && local.Weekday() != time.Sunday && !r.IsHoliday(m, local) {
		last := atClock(local, r.sessionCloseClock(m, local))
		if local.Before(last) {
			return last.UTC(), nil
		}
	}
	next := r.nextTradingDay(m, local)
	return atClock(next, r.sessionCloseClock(m, next)).UTC(), nil
}

// AddBusinessDays follows the versioned holiday calendar for call deadlines.
func (r RuleSet) AddBusinessDays(m Market, from time.Time, days int) (time.Time, error) {
	loc, err := r.Location(m)
	if err != nil {
		return time.Time{}, err
	}
	t := from.In(loc)
	for added := 0; added < days; {
		t = t.AddDate(0, 0, 1)
		if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday || r.IsHoliday(m, t) {
			continue
		}
		added++
	}
	h, mm := parseClock(r.ByMarket(m).Margin.CallDeadlineLocal)
	return time.Date(t.Year(), t.Month(), t.Day(), h, mm, 0, 0, loc).UTC(), nil
}

func (r RuleSet) MarginInterest(currency money.Currency, market Market, side string, notional money.Money, days int) money.Money {
	terms := r.ByMarket(market).Margin
	rate := terms.BuyInterestAnnual
	if side == "SHORT" {
		rate = terms.BorrowFeeAnnual
	}
	if days <= 0 || !notional.Amount.IsPositive() {
		return money.Zero(currency)
	}
	amount := notional.Amount.Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(int64(days)))
	return money.Money{Amount: amount, Currency: currency}
}

func (r RuleSet) ValidateShort(instrumentQuoteType string, price decimal.Decimal) error {
	for _, typ := range r.Short.EligibleQuoteTypes {
		if instrumentQuoteType == typ && price.GreaterThanOrEqual(r.Short.MinPrice) {
			return nil
		}
	}
	return fmt.Errorf("this instrument is not eligible for the app's synthetic short policy")
}

func CurrentProfilesForDoc() []string {
	return []string{
		"JP initial 30%, maintenance 20%, minimum deposit JPY 300,000, call by 15:30 two business days later, emergency liquidation below 10%.",
		"US initial 50%, maintenance 30%, minimum deposit JPY 300,000 equivalent, buy interest 4.50%, borrow fee 2.00%, call two business days at 16:00 local (app deadline time).",
	}
}
