package application

import (
	"testing"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/domain/money"
)

func TestDisplayPriceKeepsSubCentUSD(t *testing.T) {
	for in, want := range map[string]string{"0.1234": "$0.1234", "1.5000": "$1.50", "12": "$12.00", "3.10": "$3.10"} {
		if got := displayPrice(decimal.RequireFromString(in), money.USD); got != want {
			t.Errorf("displayPrice(%s)=%s, want %s", in, got, want)
		}
	}
}
