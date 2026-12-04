package application

import (
	"context"
	"strings"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

// Notification text is read on a lock screen and in a list: the company
// name, what happened in Japanese, and amounts with their currency.

func tradeVerb(o storage.Order) string {
	switch {
	case o.Product == rules.Margin && o.Effect == rules.Close:
		return "返済"
	case o.Product == rules.Margin && o.Side == trading.Sell:
		return "売建"
	case o.Product == rules.Margin:
		return "買建"
	case o.Side == trading.Sell:
		return "売却"
	default:
		return "買付"
	}
}

func displayQuantity(q decimal.Decimal) string {
	s := q.Round(6).String()
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s + "株"
}

func displayPrice(p decimal.Decimal, ccy money.Currency) string {
	if ccy == money.USD {
		// At least cents, but keep sub-cent precision so the notice matches the fill.
		if v := p.String(); strings.IndexByte(v, '.') >= 0 && len(v)-strings.IndexByte(v, '.')-1 > 2 {
			return "$" + v
		}
		return "$" + p.StringFixed(2)
	}
	return "¥" + groupDigits(p)
}

func groupDigits(d decimal.Decimal) string {
	s := d.String()
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i:]
	}
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + b.String() + frac
}

// instrumentLabel prefers the stored (Japanese, for JP) name over the code.
func (s *Service) instrumentLabel(ctx context.Context, instrumentID, fallback string) string {
	if in, err := s.Store.Instrument(ctx, instrumentID); err == nil && in.Name != "" {
		return in.Name
	}
	return fallback
}
