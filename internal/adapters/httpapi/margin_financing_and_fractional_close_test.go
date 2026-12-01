package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"
)

// Client-oriented contract: same displayed estimate, then immutable confirmed
// input, actual cash and ledger, public GET, and an idempotent replay.
func TestClientMarginCloseContract(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		for _, settle := range []money.Currency{money.JPY, money.USD} {
			if market == rules.JP && settle == money.USD {
				continue
			}
			for _, side := range []string{"LONG", "SHORT"} {
				for _, partial := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s-%s-%s-partial%v", market, settle, side, partial), func(t *testing.T) {
						st, svc, ts, auth, _ := durableSetup(t)
						defer st.Close()
						defer ts.Close()
						ctx := context.Background()
						now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
						id := "JP:7203"
						ccy := money.JPY
						entry := "1000"
						exit := "1013.5"
						if market == rules.US {
							now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
							id = "US:R17"
							ccy = money.USD
							entry = "100.13"
							exit = "101.27"
							if _, e := st.UpsertInstrument(ctx, storage.Instrument{ID: id, Market: market, Exchange: "NMS", LocalSymbol: "R17", ProviderSymbol: "R17", Name: "probe", Currency: ccy, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true}); e != nil {
								t.Fatal(e)
							}
						}
						st.Now = func() time.Time { return now }
						svc.Now = st.Now
						quote := func(p string) {
							t.Helper()
							for instrument, price := range map[string]string{id: p, "FX:USDJPY": "150.13"} {
								if e := st.UpsertQuote(ctx, storage.Quote{InstrumentID: instrument, Price: decimal.RequireFromString(price), Currency: ccy, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); e != nil {
									t.Fatal(e)
								}
							}
						}
						quote(entry)
						cash := func() decimal.Decimal {
							t.Helper()
							var s string
							if e := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, auth.Account.ID).Scan(&s); e != nil {
								t.Fatal(e)
							}
							return decimal.RequireFromString(s)
						}
						if market == rules.US {
							if code, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "JPY", "amount": "20000000"}, "r17-margin-dep"); code != 200 {
								t.Fatal(code, string(b))
							}
						}
						request := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "1000", "tif": "DAY", "settlementCurrency": settle}
						if side == "SHORT" {
							request["side"] = "SELL"
						}
						var opened struct {
							Fills []storage.Fill `json:"fills"`
						}
						code, body := call(t, ts, auth.Token, "POST", "/api/v1/orders", request, "r17-open")
						if code != 201 {
							t.Fatal(code, string(body))
						}
						if e := json.Unmarshal(body, &opened); e != nil || len(opened.Fills) != 1 {
							t.Fatal(e, string(body))
						}
						// Next calendar day, before maintenance. Display and submit use same quote/time.
						now = now.Add(24 * time.Hour)
						quote(exit)
						request["effect"] = "CLOSE"
						request["side"] = "SELL"
						if side == "SHORT" {
							request["side"] = "BUY"
						}
						request["marginPositionId"] = opened.Fills[0].MarginPositionID
						if partial {
							request["quantity"] = "100"
						}
						code, body = call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", request, "")
						var est application.OrderEstimate
						if code != 200 {
							t.Fatal(code, string(body))
						}
						if e := json.Unmarshal(body, &est); e != nil || !est.CanSubmit {
							t.Fatal(e, string(body))
						}
						// Independent economic cash expectation, including one day financing.
						qty := decimal.RequireFromString(request["quantity"].(string))
						entryPrice := decimal.RequireFromString(entry)
						exitPrice := decimal.RequireFromString(exit)
						fx := decimal.NewFromInt(1)
						rate := decimal.RequireFromString("0.028")
						deposit := decimal.NewFromInt(300000)
						if side == "SHORT" {
							rate = decimal.RequireFromString("0.011")
						}
						if market == rules.US {
							fx = decimal.RequireFromString("150.13")
							deposit = entryPrice.Mul(decimal.NewFromInt(1000)).Mul(fx).Mul(decimal.RequireFromString("0.5")).Round(0)
							rate = decimal.RequireFromString("0.045")
							if side == "SHORT" {
								rate = decimal.RequireFromString("0.02")
							}
						}
						pnl := exitPrice.Sub(entryPrice).Mul(qty).Mul(fx)
						if side == "SHORT" {
							pnl = pnl.Neg()
						}
						financing := entryPrice.Mul(decimal.NewFromInt(1000)).Mul(fx).Mul(rate).Div(decimal.NewFromInt(365)).Mul(qty).Div(decimal.NewFromInt(1000)).Round(4)
						fee := decimal.RequireFromString(est.FeesNative).Mul(fx).Round(4)
						expected := deposit.Mul(qty).Div(decimal.NewFromInt(1000)).Round(4).Add(pnl).Sub(financing).Sub(fee).Round(0)
						if decimal.RequireFromString(est.TotalJPY).Cmp(expected) != 0 {
							t.Errorf("economic estimate expected%s actual%s", expected, est.TotalJPY)
						}
						before := cash()
						code, first := call(t, ts, auth.Token, "POST", "/api/v1/orders", request, "r17-close")
						var closed struct {
							Orders []storage.Order `json:"orders"`
							Fills  []storage.Fill  `json:"fills"`
						}
						if code != 201 {
							t.Fatal(code, string(first))
						}
						if e := json.Unmarshal(first, &closed); e != nil || len(closed.Fills) != 1 {
							t.Fatal(e, string(first))
						}
						f := closed.Fills[0]
						actual := cash().Sub(before)
						if !actual.Equal(expected) || f.SettledAmountJPYS != expected.String() {
							t.Errorf("expected cash%s actual%s fill%s", expected, actual, f.SettledAmountJPYS)
						}
						var led string
						if e := st.DB.QueryRow(`SELECT amount FROM ledger_entries WHERE ref_id=? AND kind='MARGIN_CLOSE'`, f.OrderID).Scan(&led); e != nil || led != actual.String() {
							t.Errorf("ledger%s cash%s err%v", led, actual, e)
						}
						code, body = call(t, ts, auth.Token, "GET", "/api/v1/orders/"+f.OrderID, nil, "")
						if code != 200 || !bytes.Contains(body, []byte(`"settledAmountJpy":"`+expected.String()+`"`)) {
							t.Errorf("GET close fill%d %s", code, body)
						}
						code, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders", request, "r17-close")
						if code != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) || !cash().Equal(before.Add(actual)) {
							t.Errorf("replay altered result or cash%d %s", code, replay)
						}
						t.Logf("notional=%s %s net estimated/actual=%sJPY side=%s financing=%s", est.GrossNative, est.Currency, actual, side, financing)
					})
				}
			}
		}
	}
}

func TestClientEasyExactTinyAndFrozenSnapshot(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		for _, settle := range []money.Currency{money.JPY, money.USD} {
			if market == rules.JP && settle == money.USD {
				continue
			}
			t.Run(fmt.Sprintf("%s-%s", market, settle), func(t *testing.T) {
				st, svc, ts, _, _ := durableSetup(t)
				defer st.Close()
				defer ts.Close()
				ctx := context.Background()
				now := st.Now()
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				auth, e := svc.Register(ctx, application.RegisterInput{Email: "r17easy@example.com", Password: "ordinary password", Mode: rules.Easy, InitialFunds: "2000000"})
				if e != nil {
					t.Fatal(e)
				}
				id := "JP:7203"
				ccy := money.JPY
				price := "1000"
				if market == rules.US {
					id = "US:R17E"
					ccy = money.USD
					price = "100"
					if _, e := st.UpsertInstrument(ctx, storage.Instrument{ID: id, Market: market, Exchange: "NMS", LocalSymbol: "R17E", ProviderSymbol: "R17E", Name: "probe", Currency: ccy, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true}); e != nil {
						t.Fatal(e)
					}
				}
				quote := func(p string) {
					t.Helper()
					for instrument, value := range map[string]string{id: p, "FX:USDJPY": "150"} {
						if e := st.UpsertQuote(ctx, storage.Quote{InstrumentID: instrument, Price: decimal.RequireFromString(value), Currency: ccy, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); e != nil {
							t.Fatal(e)
						}
					}
				}
				quote(price)
				if settle == money.USD {
					code, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+auth.Account.ID+"/deposits", map[string]string{"currency": "USD", "amount": "10000"}, "r17-dep")
					if code != 200 {
						t.Fatal(code, string(b))
					}
				}
				buy := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": "BUY", "type": "easy", "amountJpy": "10000", "settlementCurrency": settle}
				if code, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", buy, "r17-buy"); code != 201 {
					t.Fatal(code, string(b))
				}
				// Supported corporate action creates nine-place exact owned quantity, worth
				// a normal amount; request precision stays six places for manual input.
				now = now.Add(24 * time.Hour)
				if market == rules.US {
					now = now.Add(6 * time.Hour)
				}
				action, e := st.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: "r17-tiny", InstrumentID: id, ActionType: "SPLIT", ExDate: now.Format("2006-01-02"), Ratio: decimal.RequireFromString("0.000000001"), Currency: ccy, Status: "VERIFIED", Source: "test"})
				if e != nil {
					t.Fatal(e)
				}
				if _, e := st.ApplyCorporateAction(ctx, action.ID); e != nil {
					t.Fatal(e)
				}
				quote(decimal.RequireFromString(price).Mul(decimal.NewFromInt(1000000000)).String())
				var held string
				if e := st.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id=?`, auth.Account.ID, id).Scan(&held); e != nil {
					t.Fatal(e)
				}
				sell := map[string]any{"accountId": auth.Account.ID, "instrumentId": id, "side": "SELL", "type": "easy", "sellAll": true, "settlementCurrency": settle}
				code, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", sell, "")
				var est application.OrderEstimate
				if code != 200 {
					t.Fatal(code, string(b))
				}
				if e := json.Unmarshal(b, &est); e != nil || est.Quantity != held || !est.CanSubmit {
					t.Fatal(e, string(b), held)
				}
				code, first := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", sell, "r17-tiny-all")
				if code != 201 {
					t.Fatal(code, string(first))
				}
				var out struct {
					Fill storage.Fill `json:"fill"`
				}
				if e := json.Unmarshal(first, &out); e != nil || out.Fill.QuantityS != held {
					t.Fatalf("exactqty wanted%s got%s err%v", held, first, e)
				}
				var remaining string
				if e := st.DB.QueryRow(`SELECT quantity FROM holdings WHERE account_id=? AND instrument_id=?`, auth.Account.ID, id).Scan(&remaining); (e != nil && e != sql.ErrNoRows) || (e == nil && remaining != "0") {
					t.Fatalf("dust=%s err%v", remaining, e)
				}
				code, replay := call(t, ts, auth.Token, "POST", "/api/v1/orders/easy", sell, "r17-tiny-all")
				if code != 201 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) {
					t.Fatal("replay", code, string(replay))
				}
				t.Logf("exact tiny holding%s liquidated without dust", held)
			})
		}
	}
}
