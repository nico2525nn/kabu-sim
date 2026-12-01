package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// Independent public HTTP control: closed-session Full admission, later live
// execution at changed price/FX, original reply replay, and replay after restart.
func TestDeferredFillSnapshotAndRestart(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		for _, settle := range []money.Currency{money.JPY, money.USD} {
			if market == rules.JP && settle == money.USD {
				continue
			}
			t.Run(fmt.Sprintf("%s-%s", market, settle), func(t *testing.T) {
				st, svc, ts, auth, dbpath := durableSetup(t)
				ctx := context.Background()
				now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				inst := "JP:7203"
				native := money.JPY
				if market == rules.US {
					inst = "US:AAPL"
					native = money.USD
					if _, err := st.UpsertInstrument(ctx, storage.Instrument{ID: inst, Market: market, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: native, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true}); err != nil {
						t.Fatal(err)
					}
				}
				quote := func(id, p string) storage.Quote {
					q := storage.Quote{InstrumentID: id, Price: decimal.RequireFromString(p), Currency: native, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}
					if err := st.UpsertQuote(ctx, q, "{}"); err != nil {
						t.Fatal(err)
					}
					return q
				}
				quote(inst, "100.13")
				quote("FX:USDJPY", "149.89")
				if settle == money.USD {
					if c, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "USD", "amount": "20000"}, "r13-usd"); c != 200 {
						t.Fatalf("deposit %d %s", c, b)
					}
				}
				cash := func() decimal.Decimal {
					var x string
					if err := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency=?`, auth.Account.ID, settle).Scan(&x); err != nil {
						t.Fatal(err)
					}
					return decimal.RequireFromString(x)
				}
				before := cash()
				cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": inst, "side": "BUY", "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": settle}
				c, first := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r13-deferred")
				if c != 201 {
					t.Fatalf("place %d %s", c, first)
				}
				var out struct {
					Orders []storage.Order `json:"orders"`
					Fills  []storage.Fill  `json:"fills"`
				}
				if err := json.Unmarshal(first, &out); err != nil {
					t.Fatal(err)
				}
				if len(out.Orders) != 1 || string(out.Orders[0].Status) != "PENDING" || len(out.Fills) != 0 || !cash().Equal(before) {
					t.Fatalf("closed-session semantics %s", first)
				}
				now = time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
				if market == rules.US {
					now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
				}
				quote("FX:USDJPY", "151.37")
				q := quote(inst, "101.11")
				if err := svc.EvaluateQuote(ctx, inst, q); err != nil {
					t.Fatal(err)
				}
				c, b := call(t, ts, auth.Token, "GET", "/api/v1/orders/"+out.Orders[0].ID, nil, "")
				var actual struct {
					Order storage.Order  `json:"order"`
					Fills []storage.Fill `json:"fills"`
				}
				if c != 200 {
					t.Fatal(c, string(b))
				}
				if err := json.Unmarshal(b, &actual); err != nil {
					t.Fatal(err)
				}
				if string(actual.Order.Status) != "FILLED" || len(actual.Fills) != 1 {
					t.Fatalf("later fill %s", b)
				}
				f := actual.Fills[0]
				fee := decimal.Zero
				if market == rules.US {
					fee = decimal.NewFromInt(22)
				}
				if !decimal.RequireFromString(f.FeeNativeS).Equal(fee) {
					t.Errorf("commission expected%s actual%s", fee, f.FeeNativeS)
				}
				want := decimal.NewFromInt(100).Mul(decimal.RequireFromString("101.11")).Add(fee)
				rate := decimal.RequireFromString("151.37")
				if market == rules.US && settle == money.JPY {
					rate = rate.Add(decimal.RequireFromString("0.25"))
					want = want.Mul(rate)
				}
				want = want.Round(settle.Scale())
				if !before.Sub(cash()).Equal(want) {
					t.Errorf("ledger expected%s actual%s", want, before.Sub(cash()))
				}
				if market == rules.US && !decimal.RequireFromString(f.FXRateS).Equal(rate) {
					t.Errorf("FX metadata expected%s actual%s", rate, f.FXRateS)
				}
				c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r13-deferred")
				if c != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(b)) {
					t.Errorf("post-fill replay changed: %d original%s actual%s", c, first, b)
				}
				ts.Close()
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
				st2, err := storage.Open(dbpath)
				if err != nil {
					t.Fatal(err)
				}
				defer st2.Close()
				st2.Now = func() time.Time { return now }
				svc2 := application.New(st2, nil)
				svc2.Now = st2.Now
				ts2 := httptest.NewServer(httpapi.New(svc2, httpapi.Config{}, nil).Handler())
				defer ts2.Close()
				c, b = call(t, ts2, auth.Token, "POST", "/api/v1/orders", cmd, "r13-deferred")
				if c != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(b)) {
					t.Errorf("restart replay changed: %d %s", c, b)
				}
				var count int
				if err := st2.DB.QueryRow(`SELECT COUNT(*) FROM fills WHERE account_id=?`, auth.Account.ID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 1 {
					t.Errorf("fill count %d", count)
				}
				t.Logf("PENDING -> FILLED at changed quote/FX, cash debit=%s%s, exact original+restart replay", want, settle)
			})
		}
	}
}

// Finding [P2]: Web offers GTD but never provides validUntil. Public estimate
// says canSubmit=true; pressing confirmation deterministically returns 400.
func TestGTDEstimateMustRejectMissingDeadline(t *testing.T) {
	st, _, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "CASH", "effect": "OPEN", "type": "LIMIT", "quantity": "100", "limitPrice": "900", "tif": "GTD", "settlementCurrency": "JPY"}
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
	if c != 400 {
		t.Fatalf("missing GTD deadline must fail estimation: HTTP %d %s", c, b)
	}
	status, placed := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r13-no-deadline")
	if status != 400 {
		t.Fatalf("missing deadline must also fail execution: HTTP %d %s", status, placed)
	}
	cmd["validUntil"] = st.Now().Add(time.Hour).Format(time.RFC3339)
	if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r13-good-deadline"); c != 201 {
		t.Fatalf("positive control %d %s", c, b)
	}
}
