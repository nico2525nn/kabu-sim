package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func TestGTDInvalidChangedAndExpiredReplay(t *testing.T) {
	st, svc, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	now := st.Now()
	st.Now = func() time.Time { return now }
	svc.Now = st.Now
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "CASH", "effect": "OPEN", "type": "LIMIT", "quantity": "100", "limitPrice": "900", "tif": "GTD", "settlementCurrency": "JPY"}
	for _, d := range []string{"", "bad-date", now.Add(-time.Second).Format(time.RFC3339), now.Format(time.RFC3339)} {
		cmd["validUntil"] = d
		for _, path := range []string{"/api/v1/orders/estimate", "/api/v1/orders"} {
			if c, b := call(t, ts, auth.Token, "POST", path, cmd, "bad-"+path+"-"+d); c != 400 {
				t.Errorf("deadline %q path %s: expected400 actual%d %s", d, path, c, b)
			}
		}
	}
	deadline := now.Add(time.Minute)
	cmd["validUntil"] = deadline.Format(time.RFC3339)
	if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, ""); c != 200 {
		t.Fatalf("valid estimate %d %s", c, b)
	}
	c, first := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "gtd-original")
	if c != 201 {
		t.Fatalf("valid place %d %s", c, first)
	}
	var response struct {
		Orders []storage.Order `json:"orders"`
	}
	_ = json.Unmarshal(first, &response)
	if len(response.Orders) != 1 || response.Orders[0].ExpiresAt == nil || !response.Orders[0].ExpiresAt.Equal(deadline) {
		t.Fatalf("expiry snapshot %s", first)
	}
	cmd["validUntil"] = deadline.Add(time.Minute).Format(time.RFC3339)
	if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "gtd-original"); c != 409 {
		t.Errorf("changed deadline must conflict %d %s", c, b)
	}
	cmd["validUntil"] = deadline.Format(time.RFC3339)
	now = deadline
	rep := svc.RunMaintenance(context.Background())
	if len(rep.Errors) > 0 || rep.Expired != 1 {
		t.Fatalf("maintenance %+v", rep)
	}
	c, b := call(t, ts, auth.Token, "GET", "/api/v1/orders/"+response.Orders[0].ID, nil, "")
	if c != 200 || !bytes.Contains(b, []byte(`"status":"EXPIRED"`)) {
		t.Fatalf("expired detail %d %s", c, b)
	}
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "gtd-original")
	if c != 201 || !bytes.Equal(bytes.TrimSpace(b), bytes.TrimSpace(first)) {
		t.Errorf("replay after expiry expected original exact201: %d %s", c, b)
	}
	if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "gtd-new"); c != 400 {
		t.Errorf("new expired command expected400: %d %s", c, b)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM reservations WHERE account_id=? AND status='ACTIVE'`, auth.Account.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("expiry retained reservations %d", n)
	}
	t.Log("PASS invalid, changed deadline conflict, exact expiry, released reservation, historical same-key replay")
}

func TestMarginPreviewSettlementAndFullResponse(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		for _, settle := range []money.Currency{money.JPY, money.USD} {
			if market == rules.JP && settle == money.USD {
				continue
			}
			t.Run(fmt.Sprintf("%s-%s", market, settle), func(t *testing.T) {
				st, svc, ts, auth, _ := durableSetup(t)
				defer st.Close()
				defer ts.Close()
				ctx := context.Background()
				now := st.Now()
				id := "JP:7203"
				native := money.JPY
				price := "1000"
				if market == rules.US {
					now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
					id = "US:AAPL"
					native = money.USD
					price = "100.13"
					_, e := st.UpsertInstrument(ctx, storage.Instrument{ID: id, Market: market, Exchange: "NMS", LocalSymbol: "AAPL", ProviderSymbol: "AAPL", Name: "Apple", Currency: native, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
					if e != nil {
						t.Fatal(e)
					}
				}
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				for instrument, p := range map[string]string{id: price, "FX:USDJPY": "150"} {
					if e := st.UpsertQuote(ctx, storage.Quote{InstrumentID: instrument, Price: decimal.RequireFromString(p), Currency: native, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); e != nil {
						t.Fatal(e)
					}
				}
				cash := func(currency money.Currency) decimal.Decimal {
					var s string
					e := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency=?`, auth.Account.ID, currency).Scan(&s)
					if e != nil {
						return decimal.Zero
					}
					return decimal.RequireFromString(s)
				}
				cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": settle}
				c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
				if c != 200 {
					t.Fatalf("estimate %d %s", c, b)
				}
				var est application.OrderEstimate
				_ = json.Unmarshal(b, &est)
				if !est.CanSubmit {
					t.Errorf("JPY=%s USD=%s reservation=%s required=%s available=%s: JPY margin collateral exists but estimate rejected %s", cash(money.JPY), cash(money.USD), est.ReservationCurrency, est.RequiredCash, est.AvailableCash, b)
				}
				if settle == money.USD {
					// Positive control: make USD balance nonzero, without changing JPY funding.
					if c, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "USD", "amount": "20000"}, "usd"); c != 200 {
						t.Fatal(c, string(b))
					}
					c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
					_ = json.Unmarshal(b, &est)
					if c != 200 || !est.CanSubmit {
						t.Fatalf("USD positive control %d %s", c, b)
					}
				}
				beforeJPY, beforeUSD := cash(money.JPY), cash(money.USD)
				c, first := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "margin-open")
				if c != 201 {
					t.Fatalf("place %d %s", c, first)
				}
				var out struct {
					Orders []storage.Order `json:"orders"`
					Fills  []storage.Fill  `json:"fills"`
				}
				_ = json.Unmarshal(first, &out)
				if len(out.Orders) != 1 || len(out.Fills) != 1 || string(out.Orders[0].Status) != "FILLED" {
					t.Fatalf("immediate Full response %s", first)
				}
				debit := beforeJPY.Sub(cash(money.JPY))
				t.Logf("OPEN settlement=%s preview required=%s%s actual debit=%sJPY USDdelta=%s fillFX=%s", settle, est.RequiredCash, est.ReservationCurrency, debit, cash(money.USD).Sub(beforeUSD), out.Fills[0].FXRateS)
				c, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "margin-open")
				if c != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) || !cash(money.JPY).Equal(beforeJPY.Sub(debit)) {
					t.Errorf("open replay changed/mutated %d %s", c, replay)
				}
				cmd["side"] = "SELL"
				cmd["effect"] = "CLOSE"
				cmd["marginPositionId"] = out.Fills[0].MarginPositionID
				c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
				if c != 200 {
					t.Fatalf("close estimate %d %s", c, b)
				}
				_ = json.Unmarshal(b, &est)
				if !est.CanSubmit {
					t.Fatalf("close blocked %s", b)
				}
				c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "margin-close")
				if c != 201 {
					t.Fatalf("close %d %s", c, b)
				}
				var closed struct {
					Fills []storage.Fill `json:"fills"`
				}
				_ = json.Unmarshal(b, &closed)
				if len(closed.Fills) != 1 {
					t.Fatal(string(b))
				}
				fee := decimal.RequireFromString(out.Fills[0].FeeJPYS).Add(decimal.RequireFromString(closed.Fills[0].FeeJPYS)).Round(0)
				if !beforeJPY.Sub(cash(money.JPY)).Equal(fee) {
					t.Errorf("same-price margin roundtrip expected fee loss%s actual%s", fee, beforeJPY.Sub(cash(money.JPY)))
				}
				if !beforeUSD.Equal(cash(money.USD)) {
					t.Errorf("USD cash unexpectedly changed")
				}
				t.Logf("CLOSE preview=%sJPY actual cash receipt=%sJPY final loss=%sJPY", est.TotalJPY, closed.Fills[0].SettledAmountJPYS, beforeJPY.Sub(cash(money.JPY)))
			})
		}
	}
}
