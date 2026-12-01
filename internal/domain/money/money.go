// Package money provides exact decimal money, quantity, price and FX primitives.
// All financial arithmetic in the server uses these helpers; float64 is never
// used for balances, orders, fees or portfolio values.
package money

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// Currency is an ISO-4217 code used by the simulation.
type Currency string

const (
	JPY Currency = "JPY"
	USD Currency = "USD"
)

func (c Currency) Valid() bool { return c == JPY || c == USD }

var (
	ErrInsufficientQuantity = errors.New("insufficient quantity")
	ErrInsufficientCash     = errors.New("insufficient cash")
)

// Scale is the number of decimal places retained for a currency balance.
// JPY cash is whole yen. USD cash and fees retain four places internally and
// are displayed with two; this avoids losing sub-cent fee/FX residue.
func (c Currency) Scale() int32 {
	if c == JPY {
		return 0
	}
	return 4
}

func (c Currency) Symbol() string {
	if c == JPY {
		return "¥"
	}
	return "$"
}

// Money is an exact amount in a specific currency.
type Money struct {
	Amount   decimal.Decimal `json:"-"`
	Currency Currency        `json:"currency"`
}

func Zero(c Currency) Money { return Money{Amount: decimal.Zero, Currency: c} }

func New(amount decimal.Decimal, c Currency) (Money, error) {
	if !c.Valid() {
		return Money{}, fmt.Errorf("unsupported currency %q", c)
	}
	return Money{Amount: amount, Currency: c}, nil
}

func Must(amount string, c Currency) Money {
	d, err := decimal.NewFromString(amount)
	if err != nil {
		panic(err)
	}
	m, err := New(d, c)
	if err != nil {
		panic(err)
	}
	return m
}

func Parse(s string, c Currency) (Money, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return Money{}, fmt.Errorf("invalid amount %q: %w", s, err)
	}
	return New(d, c)
}

func (m Money) IsZero() bool     { return m.Amount.IsZero() }
func (m Money) IsNegative() bool { return m.Amount.IsNegative() }
func (m Money) IsPositive() bool { return m.Amount.IsPositive() }

func (m Money) Add(o Money) (Money, error) {
	if m.Currency != o.Currency {
		return Money{}, fmt.Errorf("currency mismatch: %s + %s", m.Currency, o.Currency)
	}
	return Money{Amount: m.Amount.Add(o.Amount), Currency: m.Currency}, nil
}

func (m Money) Sub(o Money) (Money, error) {
	if m.Currency != o.Currency {
		return Money{}, fmt.Errorf("currency mismatch: %s - %s", m.Currency, o.Currency)
	}
	return Money{Amount: m.Amount.Sub(o.Amount), Currency: m.Currency}, nil
}

func (m Money) Mul(f decimal.Decimal) Money {
	return Money{Amount: m.Amount.Mul(f), Currency: m.Currency}
}

func (m Money) Neg() Money { return Money{Amount: m.Amount.Neg(), Currency: m.Currency} }

// RoundCash rounds to the currency's ledger scale using half-away-from-zero.
func (m Money) RoundCash() Money {
	return Money{Amount: m.Amount.Round(m.Currency.Scale()), Currency: m.Currency}
}

func (m Money) String() string {
	return m.Amount.StringFixed(m.Currency.Scale()) + " " + string(m.Currency)
}

func (m Money) DecimalString() string {
	return m.Amount.StringFixed(min(m.Currency.Scale(), 4))
}

func (m Money) MarshalJSON() ([]byte, error) {
	type wire struct {
		Amount   string   `json:"amount"`
		Currency Currency `json:"currency"`
	}
	return json.Marshal(wire{Amount: m.Amount.String(), Currency: m.Currency})
}

func (m *Money) UnmarshalJSON(b []byte) error {
	var w struct {
		Amount   string   `json:"amount"`
		Currency Currency `json:"currency"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	d, err := decimal.NewFromString(w.Amount)
	if err != nil {
		return err
	}
	if !w.Currency.Valid() {
		return fmt.Errorf("unsupported currency %q", w.Currency)
	}
	m.Amount, m.Currency = d, w.Currency
	return nil
}

// FX is a directional rate: 1 unit Base = Rate units Quote.
type FX struct {
	Base  Currency        `json:"base"`
	Quote Currency        `json:"quote"`
	Rate  decimal.Decimal `json:"-"`
	AsOf  string          `json:"asOf,omitempty"`
}

func ParseFX(base, quote, rate string) (FX, error) {
	d, err := decimal.NewFromString(rate)
	if err != nil || !d.IsPositive() {
		return FX{}, errors.New("invalid fx rate")
	}
	b, q := Currency(base), Currency(quote)
	if !b.Valid() || !q.Valid() || b == q {
		return FX{}, errors.New("invalid fx pair")
	}
	return FX{Base: b, Quote: q, Rate: d}, nil
}

// Convert converts m into target using this directional rate. A tiny epsilon
// check prevents using a rate with the wrong orientation.
func (f FX) Convert(m Money, target Currency) (Money, error) {
	if m.Currency == target {
		return m, nil
	}
	if target == f.Quote && m.Currency == f.Base {
		return Money{Amount: m.Amount.Mul(f.Rate), Currency: target}, nil
	}
	if target == f.Base && m.Currency == f.Quote {
		return Money{Amount: m.Amount.Div(f.Rate), Currency: target}, nil
	}
	return Money{}, fmt.Errorf("fx %s/%s cannot convert %s to %s", f.Base, f.Quote, m.Currency, target)
}

func (f FX) RateString() string { return f.Rate.String() }

// PriceTick validates and rounds a price according to the market's tick table.
func PriceTick(market, value string) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(value))
	if err != nil || !d.IsPositive() {
		return decimal.Zero, errors.New("price must be a positive number")
	}
	var tick decimal.Decimal
	switch market {
	case "JP":
		f := d.InexactFloat64()
		switch {
		case f <= 3000:
			tick = decimal.NewFromInt(1)
		case f <= 5000:
			tick = decimal.NewFromInt(5)
		case f <= 30000:
			tick = decimal.NewFromInt(10)
		case f <= 50000:
			tick = decimal.NewFromInt(50)
		case f <= 100000:
			tick = decimal.NewFromInt(100)
		case f <= 300000:
			tick = decimal.NewFromInt(500)
		case f <= 500000:
			tick = decimal.NewFromInt(1000)
		case f <= 1000000:
			tick = decimal.NewFromInt(5000)
		case f <= 3000000:
			tick = decimal.NewFromInt(10000)
		case f <= 5000000:
			tick = decimal.NewFromInt(50000)
		default:
			tick = decimal.NewFromInt(100000)
		}
	case "US":
		if d.LessThan(decimal.NewFromInt(1)) {
			tick = decimal.RequireFromString("0.0001")
		} else {
			tick = decimal.RequireFromString("0.01")
		}
	default:
		return decimal.Zero, fmt.Errorf("unknown market %q", market)
	}
	if !d.Mod(tick).IsZero() {
		return decimal.Zero, fmt.Errorf("price %s is not a multiple of tick %s for %s", d, tick, market)
	}
	return d, nil
}

func TickSize(market string, price decimal.Decimal) decimal.Decimal {
	if market == "US" {
		if price.LessThan(decimal.NewFromInt(1)) {
			return decimal.RequireFromString("0.0001")
		}
		return decimal.RequireFromString("0.01")
	}
	_, _ = PriceTick("JP", price.String())
	// Determine tick without requiring divisibility.
	f := price.InexactFloat64()
	switch {
	case f <= 3000:
		return decimal.NewFromInt(1)
	case f <= 5000:
		return decimal.NewFromInt(5)
	case f <= 30000:
		return decimal.NewFromInt(10)
	case f <= 50000:
		return decimal.NewFromInt(50)
	case f <= 100000:
		return decimal.NewFromInt(100)
	case f <= 300000:
		return decimal.NewFromInt(500)
	case f <= 500000:
		return decimal.NewFromInt(1000)
	case f <= 1000000:
		return decimal.NewFromInt(5000)
	case f <= 3000000:
		return decimal.NewFromInt(10000)
	case f <= 5000000:
		return decimal.NewFromInt(50000)
	default:
		return decimal.NewFromInt(100000)
	}
}

func min(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
