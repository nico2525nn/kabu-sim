package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// Ordinary supported amount purchase, then supported 1:10 reverse split.
// There is no direct holding mutation, malformed request, or external input attack.
func TestReverseSplitExactLiquidation(t *testing.T) {
	for _, exit := range []string{"all", "remainder"} {
		t.Run(exit, func(t *testing.T) {
			st, svc, ts, _, _ := durableSetup(t)
			defer st.Close()
			defer ts.Close()
			ctx := context.Background()
			now := st.Now()
			st.Now = func() time.Time { return now }
			svc.Now = st.Now
			auth, err := svc.Register(ctx, application.RegisterInput{Email: "r16@example.com", Password: "ordinary password", Mode: rules.Easy, InitialFunds: "2000000"})
			if err != nil {
				t.Fatal(err)
			}
			quote := func(price string) {
				t.Helper()
				if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: "JP:7203", Price: decimal.RequireFromString(price), Currency: money.JPY, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
					t.Fatal(err)
				}
			}
			quote("3000")
			buy := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "type": "easy", "amountJpy": "10000", "settlementCurrency": "JPY"}
			if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", buy, "r16-fraction-buy"); c != 201 {
				t.Fatal(c, string(b))
			}
			var before string
			if err := st.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=?`, auth.Account.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			now = now.Add(24 * time.Hour)
			action, err := st.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: "r16-reverse", InstrumentID: "JP:7203", ActionType: "SPLIT", ExDate: now.Format("2006-01-02"), Ratio: decimal.RequireFromString("0.1"), Currency: money.JPY, Status: "VERIFIED", Source: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.ApplyCorporateAction(ctx, action.ID); err != nil {
				t.Fatal(err)
			}
			quote("30000")
			var held string
			if err := st.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=?`, auth.Account.ID).Scan(&held); err != nil {
				t.Fatal(err)
			}
			t.Logf("ordinary purchase quantity=%s -> reverse split holding=%s", before, held)
			all := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "SELL", "type": "easy", "sellAll": true, "settlementCurrency": "JPY"}
			c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", all, "")
			t.Logf("sell all estimate: HTTP%d %s", c, b)
			if c != 200 {
				t.Errorf("existing exact holding must remain liquidatable by sellAll after supported split; got%d", c)
			}
			// Only server-derived liquidation quantities bypass order-entry precision.
			explicit := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "SELL", "type": "easy", "quantity": held, "settlementCurrency": "JPY"}
			if code, body := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", explicit, ""); code != 400 {
				t.Fatalf("ordinary explicit input still requires six places: %d %s", code, body)
			}
			if exit == "all" {
				var estimate application.OrderEstimate
				if err := json.Unmarshal(b, &estimate); err != nil || estimate.Quantity != held || !estimate.CanSubmit {
					t.Fatalf("sellAll must preserve exact owned quantity %s: %s (%v)", held, b, err)
				}
				code, first := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", all, "r16-all")
				if code != 201 {
					t.Fatalf("sellAll submit %d %s", code, first)
				}
				code, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", all, "r16-all")
				var firstJSON, replayJSON any
				if err := json.Unmarshal(first, &firstJSON); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(replay, &replayJSON); err != nil {
					t.Fatal(err)
				}
				if code != 201 || !reflect.DeepEqual(firstJSON, replayJSON) {
					t.Fatalf("sellAll replay changed %d %s", code, replay)
				}
				var count int
				if err := st.DB.QueryRow(`SELECT COUNT(*) FROM holdings WHERE account_id=? AND quantity!='0'`, auth.Account.ID).Scan(&count); err != nil || count != 0 {
					t.Fatalf("sellAll must leave no dust, count=%d err=%v", count, err)
				}
				return
			}
			path := "/api/v1/accounts/" + auth.Account.ID + "/holdings/JP:7203/sell-remainder"
			c, b = call(t, ts, auth.Token, "GET", path+"/estimate", nil, "")
			if c != 200 {
				t.Fatal(c, string(b))
			}
			var est application.SellRemainderEstimateView
			if err := json.Unmarshal(b, &est); err != nil {
				t.Fatal(err)
			}
			t.Logf("remainder estimate: %s", b)
			c, b = call(t, ts, auth.Token, "POST", path, map[string]any{"quantity": est.Quantity, "price": est.Price, "expectedVersion": est.ExpectedVersion}, "r16-remainder")
			t.Logf("unchanged confirmed remainder: HTTP%d %s", c, b)
			if !est.CanSubmit || c != 200 {
				t.Errorf("unchanged executable remainder confirmation must commit; canSubmit=%v HTTP%d", est.CanSubmit, c)
			}
		})
	}
}

func TestCashPreviewFillLedgerAndReplay(t *testing.T) {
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
				qty := "100"
				if market == rules.US {
					now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
					id = "US:R16"
					native = money.USD
					price = "100.13"
					qty = "10"
					if _, err := st.UpsertInstrument(ctx, storage.Instrument{ID: id, Market: market, Exchange: "NMS", LocalSymbol: "R16", ProviderSymbol: "R16", Name: "Probe", Currency: native, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true}); err != nil {
						t.Fatal(err)
					}
				}
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				for instrument, p := range map[string]string{id: price, "FX:USDJPY": "150"} {
					if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: instrument, Price: decimal.RequireFromString(p), Currency: native, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
						t.Fatal(err)
					}
				}
				if settle == money.USD {
					if c, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "USD", "amount": "10000"}, "r16-dep"); c != 200 {
						t.Fatal(c, string(b))
					}
				}
				cash := func() decimal.Decimal {
					var s string
					if err := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency=?`, auth.Account.ID, settle).Scan(&s); err != nil {
						t.Fatal(err)
					}
					return decimal.RequireFromString(s)
				}
				for _, side := range []string{"BUY", "SELL"} {
					cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": side, "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": qty, "tif": "DAY", "settlementCurrency": settle}
					if side == "SELL" {
						cmd["effect"] = "CLOSE"
					}
					c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
					var est application.OrderEstimate
					if err := json.Unmarshal(b, &est); err != nil {
						t.Fatal(err)
					}
					if c != 200 || !est.CanSubmit {
						t.Fatal(c, string(b))
					}
					before := cash()
					c, first := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r16-"+side)
					if c != 201 {
						t.Fatal(c, string(first))
					}
					var result struct {
						Orders []storage.Order `json:"orders"`
						Fills  []storage.Fill  `json:"fills"`
					}
					if err := json.Unmarshal(first, &result); err != nil {
						t.Fatal(err)
					}
					if len(result.Fills) != 1 {
						t.Fatal(string(first))
					}
					f := result.Fills[0]
					actual := before.Sub(cash())
					if side == "SELL" {
						actual = actual.Neg()
					}
					expected := est.TotalNative
					if settle == money.JPY {
						expected = est.TotalJPY
					}
					if !actual.Equal(decimal.RequireFromString(expected)) {
						t.Errorf("preview settled=%s actual=%s", expected, actual)
					}
					var led string
					if err := st.DB.QueryRow(`SELECT amount FROM ledger_entries WHERE ref_id=? AND currency=? AND kind=?`, f.OrderID, settle, map[string]string{"BUY": "TRADE_BUY", "SELL": "TRADE_SELL"}[side]).Scan(&led); err != nil {
						t.Fatal(err)
					}
					signedActual := actual
					if side == "BUY" {
						signedActual = actual.Neg()
					}
					if !decimal.RequireFromString(led).Equal(signedActual) {
						t.Errorf("ledger=%s settled cash change=%s", led, signedActual)
					}
					c, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r16-"+side)
					if c != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) {
						t.Errorf("replay differs %d %s", c, replay)
					}
					t.Logf("%s preview=%s%s cash delta=%s fill FX=%s fillJPY=%s", side, expected, settle, actual, f.FXRateS, f.SettledAmountJPYS)
				}
			})
		}
	}
}

// Short-side settlement across both markets and currencies.
func TestShortMarginPreviewSettlementAndRoundtrip(t *testing.T) {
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
				cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": "SELL", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": settle}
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
				if !debit.Equal(decimal.RequireFromString(est.RequiredCash)) {
					t.Errorf("same frozen quote/FX: preview required=%sJPY but executed debit=%sJPY", est.RequiredCash, debit)
				}
				if !cash(money.JPY).Equal(cash(money.JPY).Round(0)) {
					t.Errorf("JPY cash must have integer precision, actual=%s", cash(money.JPY))
				}
				var openLedger string
				if err := st.DB.QueryRow(`SELECT amount FROM ledger_entries WHERE ref_id=? AND kind='MARGIN_OPEN' AND currency='JPY'`, out.Fills[0].OrderID).Scan(&openLedger); err != nil {
					t.Fatal(err)
				}
				if !decimal.RequireFromString(openLedger).Equal(debit.Neg()) {
					t.Errorf("open ledger=%s debit=%s", openLedger, debit)
				}
				c, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "margin-open")
				if c != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) || !cash(money.JPY).Equal(beforeJPY.Sub(debit)) {
					t.Errorf("open replay changed/mutated %d %s", c, replay)
				}
				cmd["side"] = "BUY"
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
