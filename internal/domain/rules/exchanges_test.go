package rules

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The collector names the market of a quote from its own copy of the venues. A
// venue missing on one side would silently stop the prices of its listings.
func TestCollectorKnowsTheSameExchanges(t *testing.T) {
	source, err := os.ReadFile("../../../services/collector/app.py")
	if err != nil {
		t.Fatal(err)
	}
	for market, want := range Exchanges {
		set := regexp.MustCompile(`(?m)^` + string(market) + `_EXCHANGES = \{(.*)\}$`).FindSubmatch(source)
		if set == nil {
			t.Fatalf("%s_EXCHANGES not found in the collector", market)
		}
		var got []string
		for _, code := range regexp.MustCompile(`"(\w+)"`).FindAllSubmatch(set[1], -1) {
			got = append(got, string(code[1]))
		}
		slices.Sort(got)
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s: collector has %v, server has %v", market, got, want)
		}
	}
}
