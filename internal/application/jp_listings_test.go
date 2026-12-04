package application

import (
	"context"
	"testing"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/rules"
)

// Japanese users search JP stocks by their Japanese name; the provider only
// supplies English names. The exchange listing fills the gap without losing
// English search, and later provider upserts keep the Japanese name.
func TestJPListingsGiveJapaneseNamesAndSearch(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	fill := e.easyBuy("10000")
	calls := 0
	e.svc.JPListings = func(context.Context) ([]storage.JPListing, error) {
		calls++
		return []storage.JPListing{
			{Code: "7203", Name: "トヨタ自動車", Segment: "プライム", Sector: "輸送用機器", Common: true},
			{Code: "9432", Name: "ＮＴＴ", Segment: "プライム", Sector: "情報・通信業", Common: true},
			{Code: "1306", Name: "ＮＥＸＴ ＦＵＮＤＳ ＴＯＰＩＸ連動型上場投信", Segment: "ETF・ETN", Common: false},
		}, nil
	}
	if n, err := e.svc.RefreshJPListings(ctx); err != nil || n != 3 {
		t.Fatalf("refresh n=%d err=%v", n, err)
	}
	if n, _ := e.svc.RefreshJPListings(ctx); n != 0 || calls != 1 {
		t.Fatalf("fresh listing must not be refetched: n=%d calls=%d", n, calls)
	}
	in, err := e.store.Instrument(ctx, "JP:7203")
	if err != nil || in.Name != "トヨタ自動車" || in.NameEN != "Toyota" || in.Segment != "プライム" || in.Sector != "輸送用機器" {
		t.Fatalf("7203 = %+v err=%v", in, err)
	}
	holdings, err := e.store.Holdings(ctx, e.acc.ID)
	if err != nil || len(holdings) != 1 || holdings[0].Name != in.Name {
		t.Fatalf("existing holding not relabelled: %+v, err=%v", holdings, err)
	}
	order, err := e.store.Order(ctx, fill.OrderID)
	if err != nil || order.Name != in.Name {
		t.Fatalf("existing order not relabelled: name=%q, err=%v", order.Name, err)
	}
	// A listed common stock the provider never returned becomes searchable;
	// an ETF row does not create an equity instrument.
	if ntt, err := e.store.Instrument(ctx, "JP:9432"); err != nil || ntt.Name != "NTT" || ntt.ProviderSymbol != "9432.T" {
		t.Fatalf("9432 = %+v err=%v", ntt, err)
	}
	if _, err := e.store.Instrument(ctx, "JP:1306"); err == nil {
		t.Fatal("ETF listing must not become an equity instrument")
	}
	for _, q := range []string{"トヨタ", "toyota", "7203", "ＮＴＴ"} {
		rows, err := e.store.SearchInstruments(ctx, q, rules.JP, 10)
		if err != nil || len(rows) == 0 {
			t.Fatalf("search %q: %v %v", q, rows, err)
		}
	}
	// A provider refresh (English name) must not undo the Japanese name.
	if _, err := e.store.UpsertInstrument(ctx, storage.Instrument{ID: "JP:7203", Market: rules.JP, Exchange: "JPX", LocalSymbol: "7203",
		ProviderSymbol: "7203.T", Name: "Toyota Motor Corporation", Currency: "JPY", QuoteType: "EQUITY", Active: true}); err != nil {
		t.Fatal(err)
	}
	in, _ = e.store.Instrument(ctx, "JP:7203")
	if in.Name != "トヨタ自動車" || in.NameEN != "Toyota Motor Corporation" {
		t.Fatalf("after provider upsert: %+v", in)
	}
}
