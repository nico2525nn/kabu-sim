package money

import (
	"strings"
	"testing"
	"time"
)

func TestParseNumber(t *testing.T) {
	for in, want := range map[string]string{"": "0", "0": "0", "95.5": "95.5", "-3": "-3", "1e3": "1000", "1e-40": "1e-40"} {
		got, err := ParseNumber(in)
		if err != nil {
			t.Errorf("ParseNumber(%q): %v", in, err)
		} else if w, _ := ParseNumber(want); !got.Equal(w) {
			t.Errorf("ParseNumber(%q) = %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{"95o", "NaN", "Infinity", "1,000", "0x10", strings.Repeat("9", 65)} {
		if got, err := ParseNumber(in); err == nil {
			t.Errorf("ParseNumber(%q) = %s, want an error", in, got)
		}
	}
}

// Comparing such a number would expand it to millions of digits.
func TestParseNumberRefusesHugeExponentsQuickly(t *testing.T) {
	start := time.Now()
	for _, in := range []string{"1e30000000", "1e-30000000", "0e30000000", "1e2147483647"} {
		if got, err := ParseNumber(in); err == nil {
			t.Errorf("ParseNumber(%q) = exponent %d, want an error", in, got.Exponent())
		}
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("refusing took %s", took)
	}
}
