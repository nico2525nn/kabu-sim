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

// The stream moves only the price. A poll whose price is older must still bring
// the day's figures, and an older poll must not take them back.
func TestDailyFiguresHaveTheirOwnClock(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now.Add(time.Minute) }
	poll := func(price, previous, volume string, at time.Time) bool {
		t.Helper()
		ok, err := st.UpsertQuoteOrdered(ctx, storage.Quote{InstrumentID: "US:AAPL", Price: decimal.RequireFromString(price), PreviousClose: decimal.RequireFromString(previous),
			Volume: decimal.RequireFromString(volume), Currency: money.USD, MarketTime: at, ProviderTime: at, MarketState: "V" + volume, Source: "poll"}, "{}")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	expect := func(price, previous, volume string) {
		t.Helper()
		q, err := st.Quote(ctx, "US:AAPL")
		if err != nil || q.PriceS != price || q.PreviousCloseS != previous || q.VolumeS != volume {
			t.Fatalf("quote = %s, previous %s, volume %s, %v; want %s, %s, %s", q.PriceS, q.PreviousCloseS, q.VolumeS, err, price, previous, volume)
		}
	}
	stream := storage.Quote{InstrumentID: "US:AAPL", Price: decimal.NewFromInt(110), Currency: money.USD, MarketTime: now.Add(500 * time.Millisecond), Source: "stream"}
	if ok, err := st.UpsertPriceOrdered(ctx, stream, "{}"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	expect("110", "0", "0")
	if poll("109", "100", "7", now.Add(-time.Second)) {
		t.Fatal("an older price became the latest")
	}
	expect("110", "100", "7")
	stream.Price, stream.MarketTime = decimal.NewFromInt(111), now.Add(time.Second)
	if ok, err := st.UpsertPriceOrdered(ctx, stream, "{}"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	expect("111", "100", "7")
	poll("90", "95", "3", now.Add(-24*time.Hour))
	expect("111", "100", "7")

	// Polling cuts the fraction off: within the same second the later arrival wins.
	stream.Price, stream.MarketTime = decimal.NewFromInt(112), now.Add(2345*time.Millisecond)
	if ok, err := st.UpsertPriceOrdered(ctx, stream, "{}"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !poll("112.5", "100", "8", now.Add(2*time.Second)) || poll("1", "100", "8", now.Add(time.Second)) {
		t.Fatal("a polled second does not compare with a streamed fraction")
	}
	expect("112.5", "100", "8")
}

// Text order must equal time order whatever the fraction, also for quotes that an
// earlier version stored with a varying width.
func TestQuoteTimesCompareAsTimes(t *testing.T) {
	path := t.TempDir() + "/db"
	st, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	base := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return base.Add(time.Minute) }
	st.Now = clock
	put := func(price int64, at time.Time) bool {
		t.Helper()
		ok, err := st.UpsertPriceOrdered(ctx, storage.Quote{InstrumentID: "JP:7203", Price: decimal.NewFromInt(price), Currency: money.JPY, MarketTime: at, ProviderTime: at, ReceivedAt: at}, "{}")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for i, ms := range []int{0, 100, 120, 1000} {
		if !put(int64(100+i), base.Add(time.Duration(ms)*time.Millisecond)) {
			t.Fatalf("newer quote at %dms refused", ms)
		}
	}
	for before, want := range map[int]string{1: "100", 110: "101", 1000: "102", 2000: "103"} {
		price, _, err := st.PreviousTradedObservation(ctx, "JP:7203", base, base.Add(time.Duration(before)*time.Millisecond), base.Add(time.Minute))
		if err != nil || price.String() != want {
			t.Errorf("before %dms: %s, %v; want %s", before, price, err, want)
		}
	}

	if _, err := st.DB.Exec(`UPDATE quotes SET market_time='2026-11-30T01:00:05Z',provider_time='2026-11-30T10:00:05+09:00',received_at='2026-11-30T01:00:05.12Z';
		INSERT INTO quotes(instrument_id,price,currency,market_time,provider_time,received_at,source,price_basis) VALUES('JP:BAD','1','JPY','bad','bad','bad','x','TRADED')`); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if st, err = storage.Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Now = clock
	if q, err := st.Quote(ctx, "JP:7203"); err != nil || !q.MarketTime.Equal(base.Add(5*time.Second)) || !q.ProviderTime.Equal(base.Add(5*time.Second)) || !q.ReceivedAt.Equal(base.Add(5120*time.Millisecond)) {
		t.Fatalf("rewritten times: %+v, %v", q, err)
	}
	if put(1, base.Add(4900*time.Millisecond)) || !put(2, base.Add(5*time.Second)) {
		t.Error("an old quote does not compare with a new one")
	}
}
