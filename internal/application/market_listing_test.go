package application

import (
	"testing"

	"kabu-sim/internal/domain/rules"
)

func TestSupportedListingBoundary(t *testing.T) {
	if !supportedListing(rules.US, "NMS", "EQUITY") || !supportedListing(rules.US, "NYQ", "EQUITY") ||
		!supportedListing(rules.US, "ASE", "EQUITY") {
		t.Fatal("supported US primary exchanges were rejected")
	}
	if !supportedListing(rules.JP, "JPX", "EQUITY") {
		t.Fatal("JPX equity was rejected")
	}
	if supportedListing(rules.US, "TOR", "EQUITY") {
		t.Fatal("foreign listing was accepted as US")
	}
	if supportedListing(rules.US, "PCX", "ETF") {
		t.Fatal("ETF was accepted as common stock")
	}
	if supportedListing(rules.JP, "JPX", "ETF") {
		t.Fatal("JP ETF was accepted as common stock")
	}
}
