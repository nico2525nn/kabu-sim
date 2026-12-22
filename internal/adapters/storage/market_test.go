package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func openTestStore(t *testing.T) *storage.Store {
	t.Helper()
	st, err := storage.Open(t.TempDir() + "/db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestQuoteOrderingCorrectionAndDedup(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", ProviderSymbol: "AAPL", LocalSymbol: "AAPL", Market: rules.US, Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
	if err != nil {
		t.Fatal(err)
	}
	q := storage.Quote{InstrumentID: "US:AAPL", Price: decimal.NewFromInt(100), Currency: money.USD, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "fixture", PriceBasis: "TRADED"}
	if _, err := st.UpsertQuoteOrdered(ctx, q, "{}"); err != nil {
		t.Fatal(err)
	}
	// Same timestamp is a correction, and must be accepted.
	q.Price = decimal.NewFromInt(101)
	if ok, err := st.UpsertQuoteOrdered(ctx, q, "{}"); err != nil || !ok {
		t.Fatalf("correction ok=%v err=%v", ok, err)
	}
	// A duplicate is not a second observation.
	if _, err := st.UpsertQuoteOrdered(ctx, q, "{}"); err != nil {
		t.Fatal(err)
	}
	var observations int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM observations WHERE instrument_id='US:AAPL'`).Scan(&observations)
	if observations != 2 {
		t.Fatalf("duplicate observation count=%d", observations)
	}
	// Older event time must not replace the latest.
	old := q
	old.Price = decimal.NewFromInt(50)
	old.MarketTime = now.Add(-time.Hour)
	old.ReceivedAt = now.Add(time.Second)
	if ok, err := st.UpsertQuoteOrdered(ctx, old, "{}"); err != nil || ok {
		t.Fatalf("older accepted ok=%v err=%v", ok, err)
	}
	latest, err := st.Quote(ctx, "US:AAPL")
	if err != nil {
		t.Fatal(err)
	}
	if !latest.Price.Equal(decimal.NewFromInt(101)) {
		t.Fatalf("latest=%s", latest.Price)
	}
}

func TestSubscriptionPriorityAndRotation(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	u, err := st.CreateUser(ctx, "storage@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 205; i++ {
		sym := decimal.NewFromInt(int64(i)).StringFixed(0)
		in, err := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:" + sym, ProviderSymbol: sym, LocalSymbol: sym, Market: rules.US, Name: sym, Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
		if err != nil {
			t.Fatal(err)
		}
		_ = st.AddWatch(ctx, u.ID, in.ID)
	}
	_, err = st.UpsertInstrument(ctx, storage.Instrument{ID: "US:PRIORITY", ProviderSymbol: "PRIORITY", LocalSymbol: "PRIORITY", Market: rules.US, Name: "Priority", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
	if err != nil {
		t.Fatal(err)
	}
	// An open alert makes this a priority subscription.
	if _, _, err := st.CreateAlert(ctx, u.ID, "US:PRIORITY", "PRIORITY", "ABOVE", "10", nil); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		ids, over, total, err := st.SubscriptionSelection(ctx, 200)
		if err != nil {
			t.Fatal(err)
		}
		if total < 206 {
			t.Fatalf("total=%d", total)
		}
		if over {
			t.Fatal("unexpected priority overcapacity")
		}
		hasPriority := false
		for _, id := range ids {
			seen[id] = true
			if id == "US:PRIORITY" {
				hasPriority = true
			}
		}
		if !hasPriority {
			t.Fatal("priority subscription was starved")
		}
	}
	if len(seen) < 206 {
		t.Fatalf("rotation covered %d/206", len(seen))
	}
}
