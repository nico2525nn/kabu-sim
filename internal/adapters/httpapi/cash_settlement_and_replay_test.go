package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"strings"
	"testing"
	"time"
)

// These tests use ordinary authenticated public HTTP commands. Only market fixtures
// are injected: balances and holdings are created via register/deposit/buy.
func TestCashMatrixAndExactReplay(t *testing.T) {
	for _, mode := range []rules.Mode{rules.Easy, rules.Full} {
		for _, pair := range []struct {
			market            rules.Market
			native, settle    money.Currency
			instrument, price string
		}{
			{rules.JP, money.JPY, money.JPY, "JP:7203", "3384"},
			{rules.US, money.USD, money.JPY, "US:AAPL", "100.13"},
			{rules.US, money.USD, money.USD, "US:AAPL", "100.13"},
		} {
			t.Run(fmt.Sprintf("%s-%s-%s", mode, pair.market, pair.settle), func(t *testing.T) {
				st, svc, ts, _, _ := durableSetup(t)
				defer ts.Close()
				defer st.Close()
				ctx := context.Background()
				now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
				if pair.market == rules.US {
					now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
				}
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				if pair.market == rules.US {
					_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: pair.instrument, Market: rules.US, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
					if err != nil {
						t.Fatal(err)
					}
				}
				for id, p := range map[string]string{pair.instrument: pair.price, "FX:USDJPY": "150"} {
					if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: id, Price: decimal.RequireFromString(p), Currency: pair.native, MarketTime: now, ProviderTime: now.Add(time.Hour), ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
						t.Fatal(err)
					}
				}
				auth, err := svc.Register(ctx, application.RegisterInput{Email: "matrix@example.com", Password: "correct horse battery", Mode: mode, InitialFunds: "2000000"})
				if err != nil {
					t.Fatal(err)
				}
				if pair.settle == money.USD {
					if code, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "USD", "amount": "20000"}, "deposit"); code != 200 {
						t.Fatalf("%d %s", code, b)
					}
				}
				cash := func() decimal.Decimal {
					var s string
					if err := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency=?`, auth.Account.ID, pair.settle).Scan(&s); err != nil {
						t.Fatal(err)
					}
					return decimal.RequireFromString(s)
				}
				for _, side := range []string{"BUY", "SELL"} {
					var version int
					if err := st.DB.QueryRow(`SELECT version FROM accounts WHERE id=?`, auth.Account.ID).Scan(&version); err != nil {
						t.Fatal(err)
					}
					command := map[string]any{"accountId": auth.Account.ID, "instrumentId": pair.instrument, "side": side, "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "100", "settlementCurrency": string(pair.settle), "expectedVersion": version}
					path := "/api/v1/orders"
					if side == "SELL" {
						command["effect"] = "CLOSE"
					}
					if mode == rules.Easy {
						path += "/easy"
						command["type"] = "easy"
						delete(command, "quantity")
						command["amountJpy"] = "10000"
						if side == "SELL" {
							delete(command, "amountJpy")
							command["sellAll"] = true
						}
					}
					code, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", command, "")
					if code != 200 {
						t.Fatalf("estimate %d %s", code, b)
					}
					var est application.OrderEstimate
					if err := json.Unmarshal(b, &est); err != nil {
						t.Fatal(err)
					}
					if !est.CanSubmit {
						t.Fatalf("not submittable: %s", b)
					}
					before := cash()
					key := "review12-" + side
					code, b = call(t, ts, auth.Token, "POST", path, command, key)
					if code != 201 {
						t.Fatalf("place %d %s", code, b)
					}
					var response struct {
						Order  storage.Order   `json:"order"`
						Fill   storage.Fill    `json:"fill"`
						Orders []storage.Order `json:"orders"`
						Fills  []storage.Fill  `json:"fills"`
					}
					if err := json.Unmarshal(b, &response); err != nil {
						t.Fatal(err)
					}
					fill := response.Fill
					if len(response.Fills) > 0 {
						fill = response.Fills[0]
					}
					fill.Quantity = decimal.RequireFromString(fill.QuantityS)
					fill.Price = decimal.RequireFromString(fill.PriceS)
					fill.FeeNative = decimal.RequireFromString(fill.FeeNativeS)
					fill.FXRate = decimal.RequireFromString(fill.FXRateS)
					if fill.ID == "" {
						t.Fatalf("no immediate fill %s", b)
					}
					after := cash()
					actual := after.Sub(before)
					if side == "BUY" {
						actual = actual.Neg()
					}
					gross := fill.Quantity.Mul(fill.Price).Round(4)
					net := gross.Add(fill.FeeNative)
					if side == "SELL" {
						net = gross.Sub(fill.FeeNative)
					}
					expected := net
					if pair.native == money.USD && pair.settle == money.JPY {
						expected = expected.Mul(fill.FXRate)
					}
					expected = expected.Round(pair.settle.Scale())
					if !actual.Equal(expected) {
						t.Errorf("ledger actual=%s computed=%s", actual, expected)
					}
					if fill.SettledAmount != actual.String() || fill.SettlementCurrency != pair.settle {
						t.Errorf("receipt settled=%s %s, booked=%s %s", fill.SettledAmount, fill.SettlementCurrency, actual, pair.settle)
					}
					persisted, err := st.Fills(context.Background(), auth.Account.ID, fill.OrderID, 10)
					if err != nil || len(persisted) != 1 || persisted[0].SettledAmount != fill.SettledAmount {
						t.Fatalf("persisted receipts=%+v, err=%v", persisted, err)
					}
					if pair.settle == money.JPY && !actual.Equal(decimal.RequireFromString(est.TotalJPY)) {
						t.Errorf("JPY preview=%s actual=%s", est.TotalJPY, actual)
					}
					t.Logf("%s qty=%s API totalNative=%s exactNative=%s API fees=%s fillFees=%s API totalJPY=%s fillJPY=%s actual%s=%s", side, fill.Quantity, est.TotalNative, net, est.FeesNative, fill.FeeNative, est.TotalJPY, fill.SettledAmountJPYS, pair.settle, actual)
					if pair.settle == money.USD && !decimal.RequireFromString(est.TotalJPY).Equal(decimal.RequireFromString(fill.SettledAmountJPYS)) {
						t.Errorf("USD settlement: preview JPY=%s fill JPY=%s; no FX conversion requested", est.TotalJPY, fill.SettledAmountJPYS)
					}
					code, replay := call(t, ts, auth.Token, "POST", path, command, key)
					if code != 201 || strings.TrimSpace(string(b)) != strings.TrimSpace(string(replay)) {
						var original, repeated map[string]any
						_ = json.Unmarshal(b, &original)
						_ = json.Unmarshal(replay, &repeated)
						t.Errorf("replay changed: HTTP %d originalOrders=%v replayOrders=%v", code, original["orders"], repeated["orders"])
					}
					if !cash().Equal(after) {
						t.Error("replay mutated cash")
					}
					command["memo"] = "different intent"
					if code, b := call(t, ts, auth.Token, "POST", path, command, key); code != 409 {
						t.Errorf("changed request must conflict: %d %s", code, b)
					}
				}
				var fills, ledgers int
				_ = st.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, auth.Account.ID).Scan(&fills)
				_ = st.DB.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind IN ('TRADE_BUY','TRADE_SELL')`, auth.Account.ID).Scan(&ledgers)
				if fills != 2 || ledgers != 2 {
					t.Errorf("fills=%d trade-ledgers=%d", fills, ledgers)
				}
			})
		}
	}
}

// A regression assertion deliberately exposes the remaining public serializer
// precision loss, independently of the mathematically correct execution engine.
func TestUSDPublicEstimatePreservesSettlementPrecision(t *testing.T) {
	f, auth := newUSRemainderFixture(t)
	code, b := call(t, f.ts, auth.Token, "POST", "/api/v1/accounts/"+f.accountID+"/deposits", map[string]string{"currency": "USD", "amount": "1000"}, "r12-usd-dep")
	if code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	command := map[string]any{"accountId": f.accountID, "instrumentId": "US:AAPL", "side": "BUY", "type": "easy", "amountJpy": "10000", "settlementCurrency": "USD"}
	code, b = call(t, f.ts, auth.Token, "POST", "/api/v1/orders/estimate", command, "")
	if code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	var est application.OrderEstimate
	_ = json.Unmarshal(b, &est)
	before := func() decimal.Decimal {
		var s string
		_ = f.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='USD'`, f.accountID).Scan(&s)
		return decimal.RequireFromString(s)
	}()
	code, b = call(t, f.ts, auth.Token, "POST", "/api/v1/orders/easy", command, "r12-usd-buy")
	if code != 201 {
		t.Fatalf("%d %s", code, b)
	}
	var response struct {
		Fill storage.Fill `json:"fill"`
	}
	_ = json.Unmarshal(b, &response)
	var after string
	_ = f.store.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='USD'`, f.accountID).Scan(&after)
	actual := before.Sub(decimal.RequireFromString(after))
	if !decimal.RequireFromString(est.FeesNative).Equal(decimal.RequireFromString(response.Fill.FeeNativeS)) {
		t.Errorf("published fees=%s; actual fill fees=%s", est.FeesNative, decimal.RequireFromString(response.Fill.FeeNativeS))
	}
	if !decimal.RequireFromString(est.TotalNative).Equal(actual) {
		t.Errorf("published totalNative=%s requiredCash=%s; actual USD debit=%s", est.TotalNative, est.RequiredCash, actual)
	}
}
