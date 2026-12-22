package application

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func loadEnv(t *testing.T, users int) (*storage.Store, *Service, []AuthResult, time.Time) {
	t.Helper()
	st, err := storage.Open(t.TempDir() + "/load.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	svc := New(st, nil)
	svc.Now = func() time.Time { return now }
	svc.BcryptCost = 4
	_, _ = st.UpsertInstrument(context.Background(), storage.Instrument{ID: "JP:7203", Market: rules.JP, Exchange: "JPX",
		LocalSymbol: "7203", ProviderSymbol: "7203.T", Name: "Toyota", Currency: money.JPY, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(100), Active: true})
	_ = st.UpsertQuote(context.Background(), storage.Quote{InstrumentID: "JP:7203", Price: decimal.NewFromInt(1000), Currency: money.JPY,
		MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}")
	results := make([]AuthResult, 0, users)
	for i := 0; i < users; i++ {
		res, err := svc.Register(context.Background(), RegisterInput{Email: fmt.Sprintf("load%d@example.com", i), Password: "correct horse battery",
			Mode: rules.Full, InitialFunds: "20000000", AccountName: "load"})
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, res)
	}
	return st, svc, results, now
}

// TestMultiuserLoadHasIsolatedBoundedLedgers runs many concurrent users and
// asserts every fill is applied once, no reservation leaks and no account
// spends another user's cash. This is a deterministic load regression, not a
// wall-clock soak; see TestSoakOrderQuoteCycle for the timed loop.
func TestMultiuserLoadHasIsolatedBoundedLedgers(t *testing.T) {
	const users, perUser = 12, 25
	st, svc, results, _ := loadEnv(t, users)
	ctx := context.Background()
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, users)
	for i := range results {
		res := results[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < perUser; n++ {
				_, orders, _, err := svc.PlaceFull(ctx, res.User.ID, OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203",
					Side: "BUY", Quantity: "100", Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
				if err != nil {
					errs <- fmt.Errorf("user %s order %d: %w", res.User.Email, n, err)
					return
				}
				if len(orders) != 1 || orders[0].Status != "FILLED" {
					errs <- fmt.Errorf("user %s order %d not filled: %+v", res.User.Email, n, orders)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	t.Logf("load: %d users x %d orders = %d fills in %s (%.1f orders/s)", users, perUser, users*perUser, elapsed, float64(users*perUser)/elapsed.Seconds())
	for _, res := range results {
		detail, err := svc.AccountDetail(ctx, res.User.ID, res.Account.ID)
		if err != nil {
			t.Fatal(err)
		}
		holdingQty := "0"
		for _, h := range detail.Holdings {
			if h.InstrumentID == "JP:7203" {
				holdingQty = h.QuantityS
			}
		}
		wantQty := decimal.NewFromInt(int64(perUser * 100)).String()
		if holdingQty != wantQty {
			t.Fatalf("user %s holding %s want %s", res.User.Email, holdingQty, wantQty)
		}
		if detail.Cash[0].Amount != "17500000" {
			t.Fatalf("user %s cash %s want 17500000", res.User.Email, detail.Cash[0].Amount)
		}
		var active, reservations, fills, notifications int
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM orders WHERE account_id=? AND status IN ('PENDING','ACTIVE')`, res.Account.ID).Scan(&active)
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM reservations WHERE account_id=? AND status='ACTIVE'`, res.Account.ID).Scan(&reservations)
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, res.Account.ID).Scan(&fills)
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND kind='EXECUTION'`, res.User.ID).Scan(&notifications)
		if active != 0 || reservations != 0 || fills != perUser || notifications != perUser {
			t.Fatalf("user %s invariant active=%d reservations=%d fills=%d notifications=%d", res.User.Email, active, reservations, fills, notifications)
		}
	}
	var negative int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM cash_balances WHERE CAST(amount AS REAL) < 0`).Scan(&negative)
	if negative != 0 {
		t.Fatalf("%d negative user cash balances", negative)
	}
}

// TestSoakOrderQuoteCycle runs a timed, concurrent buy/sell/limit-cancel loop.
// Duration defaults to 2s; KABU_SOAK_SECONDS can extend the manual run. At the
// end every user must be flat, with no leaked reservations or active orders.
func TestSoakOrderQuoteCycle(t *testing.T) {
	if testing.Short() {
		t.Skip("soak skipped in -short")
	}
	seconds := 2
	if raw := os.Getenv("KABU_SOAK_SECONDS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			seconds = n
		}
	}
	const users = 6
	st, svc, results, _ := loadEnv(t, users)
	ctx := context.Background()
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	errs := make(chan error, users)
	for i := range results {
		res := results[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := 0
			for time.Now().Before(deadline) {
				_, orders, _, err := svc.PlaceFull(ctx, res.User.ID, OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203",
					Side: "BUY", Quantity: "100", Product: "CASH", Effect: "OPEN", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
				if err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
					errs <- fmt.Errorf("soak buy: %v %+v", err, orders)
					return
				}
				_, orders, _, err = svc.PlaceFull(ctx, res.User.ID, OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203",
					Side: "SELL", Quantity: "100", Product: "CASH", Effect: "CLOSE", Type: "MARKET", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
				if err != nil || len(orders) != 1 || orders[0].Status != "FILLED" {
					errs <- fmt.Errorf("soak sell: %v %+v", err, orders)
					return
				}
				_, orders, _, err = svc.PlaceFull(ctx, res.User.ID, OrderInput{AccountID: res.Account.ID, InstrumentID: "JP:7203",
					Side: "BUY", Quantity: "100", Product: "CASH", Effect: "OPEN", Type: "LIMIT", LimitPrice: "1", TIF: "DAY", SettlementCurrency: "JPY"}, nil)
				if err != nil || len(orders) != 1 {
					errs <- fmt.Errorf("soak limit: %v %+v", err, orders)
					return
				}
				if _, err := svc.CancelOrder(ctx, res.User.ID, orders[0].ID); err != nil {
					errs <- fmt.Errorf("soak cancel: %w", err)
					return
				}
				local += 4
			}
			mu.Lock()
			total += local
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	t.Logf("soak: %d seconds, %d users, %d commands", seconds, users, total)
	for _, res := range results {
		detail, err := svc.AccountDetail(ctx, res.User.ID, res.Account.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(detail.Holdings) != 0 || len(detail.MarginPositions) != 0 {
			t.Fatalf("user %s not flat: holdings=%+v margin=%+v", res.User.Email, detail.Holdings, detail.MarginPositions)
		}
		if detail.Cash[0].Amount != "20000000" {
			t.Fatalf("user %s cash drift after round trips: %s", res.User.Email, detail.Cash[0].Amount)
		}
		var active, reservations int
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM orders WHERE account_id=? AND status IN ('PENDING','ACTIVE')`, res.Account.ID).Scan(&active)
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM reservations WHERE account_id=? AND status='ACTIVE'`, res.Account.ID).Scan(&reservations)
		if active != 0 || reservations != 0 {
			t.Fatalf("user %s leak active=%d reservations=%d", res.User.Email, active, reservations)
		}
	}
}
