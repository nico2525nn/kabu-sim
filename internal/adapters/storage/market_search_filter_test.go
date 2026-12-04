package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestSearchPrioritizesExactSymbolBeforeLimitingTheResult(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	rows := []storage.JPListing{{Code: "9432", Name: "ＮＴＴ", Common: true}}
	for i := 0; i < 25; i++ {
		rows = append(rows, storage.JPListing{Code: fmt.Sprint(5000 + i), Name: fmt.Sprint("架空9432ホールディングス", i), Common: true})
	}
	if _, err := st.ApplyJPListings(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.SearchInstruments(ctx, "９４３２", rules.JP, 20)
	if err != nil || len(got) != 20 || got[0].LocalSymbol != "9432" {
		t.Fatalf("exact symbol missing from first page: n=%d err=%v", len(got), err)
	}
	wildcard, err := st.SearchInstruments(ctx, "%", rules.JP, 20)
	if err != nil || len(wildcard) != 0 {
		t.Fatalf("literal %% matched %d listings: %v", len(wildcard), err)
	}
}

func TestSearchInstrumentsKeepsOnlySupportedListings(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	add := func(in storage.Instrument) {
		t.Helper()
		in.LotSize = decimal.NewFromInt(1)
		in.Active = true
		if _, err := st.UpsertInstrument(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	add(storage.Instrument{ID: "US:AAPL", Market: rules.US, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY"})
	add(storage.Instrument{ID: "US:LEGACY", Market: rules.US, Exchange: "", LocalSymbol: "LEGACY", ProviderSymbol: "LEGACY", Name: "Legacy common", Currency: money.USD, QuoteType: "EQUITY"})
	add(storage.Instrument{ID: "US:AAPL.TO", Market: rules.US, Exchange: "TOR", LocalSymbol: "AAPL.TO", ProviderSymbol: "AAPL.TO", Name: "Apple Toronto", Currency: money.USD, QuoteType: "EQUITY"})
	add(storage.Instrument{ID: "US:SPY", Market: rules.US, Exchange: "PCX", LocalSymbol: "SPY", ProviderSymbol: "SPY", Name: "SPY ETF", Currency: money.USD, QuoteType: "ETF"})
	add(storage.Instrument{ID: "JP:7203", Market: rules.JP, Exchange: "JPX", LocalSymbol: "7203", ProviderSymbol: "7203.T", Name: "Toyota", Currency: money.JPY, QuoteType: "EQUITY"})

	us, err := st.SearchInstruments(ctx, "aapl", rules.US, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 || us[0].ID != "US:AAPL" {
		t.Fatalf("US search leaked unsupported listings: %+v", us)
	}
	if got, err := st.SearchInstruments(ctx, "legacy", rules.US, 20); err != nil || len(got) != 1 {
		t.Fatalf("legacy blank-exchange common stock was hidden: %+v %v", got, err)
	}
	if got, err := st.SearchInstruments(ctx, "spy", rules.US, 20); err != nil || len(got) != 0 {
		t.Fatalf("ETF leaked into search: %+v %v", got, err)
	}
	jp, err := st.SearchInstruments(ctx, "7203", rules.JP, 20)
	if err != nil || len(jp) != 1 || jp[0].ID != "JP:7203" {
		t.Fatalf("JP search failed: %+v %v", jp, err)
	}
}
