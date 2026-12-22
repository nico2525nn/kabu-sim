package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func contract18Snapshot(t *testing.T, st *storage.Store) string {
	t.Helper()
	var out bytes.Buffer
	for _, table := range []string{"cash_balances", "margin_positions", "margin_accrual_events", "account_performance", "performance_flow_events", "ledger_entries", "transfers", "transfer_items", "idempotency_keys"} {
		rows, err := st.DB.Query("SELECT * FROM " + table + " ORDER BY 1")
		if err != nil {
			t.Fatal(table, err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			v := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range v {
				p[i] = &v[i]
			}
			if err := rows.Scan(p...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%s:%v\n", table, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return out.String()
}

func TestDepositDurableResponse(t *testing.T) {
	st, svc, ts, auth, dbpath := durableSetup(t)
	defer ts.Close()
	body := map[string]string{"currency": "JPY", "amount": "1000"}
	path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
	code, first := call(t, ts, auth.Token, "POST", path, body, "c18-deposit")
	if code != 200 {
		t.Fatal(code, string(first))
	}
	before := contract18Snapshot(t, st)
	code, replay := call(t, ts, auth.Token, "POST", path, body, "c18-deposit")
	if code != 200 {
		t.Fatal(code, string(replay))
	}
	if got := contract18Snapshot(t, st); got != before {
		t.Error("same-key replay mutated financial storage")
	}
	if !bytes.Equal(first, replay) {
		t.Errorf("same-key durable response mismatch: first=%s replay=%s", first, replay)
	}
	ts.Close()
	st.Close()
	next, err := storage.Open(dbpath)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.Now = st.Now
	svc = application.New(next, nil)
	svc.Now = next.Now
	ts2 := httptest.NewServer(httpapi.New(svc, httpapi.Config{}, nil).Handler())
	defer ts2.Close()
	code, restarted := call(t, ts2, auth.Token, "POST", path, body, "c18-deposit")
	if code != 200 {
		t.Fatal(code, string(restarted))
	}
	if !bytes.Equal(first, restarted) {
		t.Errorf("restart must replay complete original account summary: first=%s restarted=%s", first, restarted)
	}
}

func TestAllAccountFlowBoundary(t *testing.T) {
	for _, market := range []rules.Market{rules.JP, rules.US} {
		t.Run(string(market), func(t *testing.T) {
			var controls [2]string
			for run, preaccrue := range []bool{true, false} {
				st, svc, ts, auth, _ := durableSetup(t)
				defer st.Close()
				defer ts.Close()
				ctx := context.Background()
				now := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
				inst, ccy, entry, exit, qty, part := "JP:7203", money.JPY, "1000", "1100", "500", "100"
				if market == rules.US {
					now = time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
					inst, ccy, entry, exit, qty, part = "US:C18", money.USD, "100", "110", "30", "10"
					_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: inst, Market: market, Exchange: "NMS", LocalSymbol: "C18", ProviderSymbol: "C18", Name: "probe", Currency: ccy, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
					if err != nil {
						t.Fatal(err)
					}
				}
				st.Now = func() time.Time { return now }
				svc.Now = st.Now
				quote := func(price string) {
					t.Helper()
					if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: inst, Price: decimal.RequireFromString(price), Currency: ccy, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
						t.Fatal(err)
					}
					if err := st.SetFX(ctx, decimal.NewFromInt(150), now.Format(time.RFC3339), "test"); err != nil {
						t.Fatal(err)
					}
				}
				quote(entry)
				b, err := svc.CreateAccount(ctx, auth.User.ID, "recipient", rules.Full, money.Must("1000000", money.JPY))
				if err != nil {
					t.Fatal(err)
				}
				open := func(a, side, key string) string {
					t.Helper()
					code, data := call(t, ts, auth.Token, "POST", "/api/v1/orders", map[string]any{"accountId": a, "instrumentId": inst, "side": side, "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": qty, "tif": "DAY", "settlementCurrency": "JPY"}, key)
					if code != 201 {
						t.Fatal(code, string(data))
					}
					var r struct {
						Fills []storage.Fill `json:"fills"`
					}
					if err := json.Unmarshal(data, &r); err != nil || len(r.Fills) != 1 {
						t.Fatal(err, string(data))
					}
					return r.Fills[0].MarginPositionID
				}
				selected := open(auth.Account.ID, "BUY", "c18-long")
				open(auth.Account.ID, "SELL", "c18-short")
				open(b.ID, "BUY", "c18-recipient")
				now = now.Add(3 * 24 * time.Hour)
				quote(exit)
				if preaccrue {
					for _, a := range []string{auth.Account.ID, b.ID} {
						if err := st.AccrueMarginPositions(ctx, a, now); err != nil {
							t.Fatal(err)
						}
					}
				}
				// Failed mixed transfer reaches both whole-account accruals and cash mutations,
				// then fails on the later invalid margin asset. All effects must roll back.
				invalid := map[string]any{"fromAccountId": auth.Account.ID, "toAccountId": b.ID, "cash": []map[string]string{{"currency": "JPY", "amount": "1000"}}, "margin": []map[string]string{{"positionId": "absent", "quantity": "1"}}}
				saved := contract18Snapshot(t, st)
				if code, data := call(t, ts, auth.Token, "POST", "/api/v1/transfers", invalid, "c18-failed"); code != 404 {
					t.Fatal(code, string(data))
				}
				if got := contract18Snapshot(t, st); got != saved {
					t.Fatal("failed transaction leaked accrual/cash/flow/idempotency records")
				}
				path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
				if code, data := call(t, ts, auth.Token, "POST", path, map[string]string{"currency": "JPY", "amount": "300000"}, "c18-flowdeposit"); code != 200 {
					t.Fatal(code, string(data))
				}
				in := map[string]any{"fromAccountId": auth.Account.ID, "toAccountId": b.ID, "cash": []map[string]string{{"currency": "JPY", "amount": "500000"}}, "margin": []map[string]string{{"positionId": selected, "quantity": part}}}
				beforePreview := contract18Snapshot(t, st)
				code, data := call(t, ts, auth.Token, "POST", "/api/v1/transfers/preview", in, "")
				if code != 200 {
					t.Fatal(code, string(data))
				}
				var preview application.TransferPreview
				if err := json.Unmarshal(data, &preview); err != nil {
					t.Fatal(err)
				}
				if !preview.CanSubmit {
					t.Fatal(string(data))
				}
				if contract18Snapshot(t, st) != beforePreview {
					t.Fatal("preview mutated storage")
				}
				code, data = call(t, ts, auth.Token, "POST", "/api/v1/transfers", in, "c18-flowtransfer")
				if code != 201 {
					t.Fatal(code, string(data))
				}
				var result storage.TransferResult
				if err := json.Unmarshal(data, &result); err != nil {
					t.Fatal(err)
				}
				if preview.ValueJPY != result.ValueJPY {
					t.Errorf("as-of preview value%s actual%s", preview.ValueJPY, result.ValueJPY)
				}
				after := contract18Snapshot(t, st)
				code, replay := call(t, ts, auth.Token, "POST", "/api/v1/transfers", in, "c18-flowtransfer")
				if code != 201 || !bytes.Equal(bytes.TrimSpace(data), bytes.TrimSpace(replay)) {
					t.Fatalf("transfer replay differs %d %s / %s", code, data, replay)
				}
				if contract18Snapshot(t, st) != after {
					t.Fatal("transfer replay mutated storage")
				}
				for i, a := range []string{auth.Account.ID, b.ID} {
					if err := st.AccrueMarginPositions(ctx, a, now); err != nil {
						t.Fatal(err)
					}
					d, err := svc.AccountDetail(ctx, auth.User.ID, a)
					if err != nil {
						t.Fatal(err)
					}
					if d.ReturnPercent == nil {
						t.Fatal("missing TWR")
					}
					signature := fmt.Sprintf("%s/%s/%s/%s", d.TotalAssetsJPY, d.FundingJPY, d.InvestmentPNLJPY, *d.ReturnPercent)
					if run == 0 {
						controls[i] = signature
					} else if controls[i] != signature {
						t.Errorf("maintenance ordering changed whole-account result expected%s actual%s", controls[i], signature)
					}
					// At an instantaneous flow the return stays the independently computed pre-flow return.
					terms := svc.Rules.ByMarket(market).Margin
					notional := decimal.RequireFromString(qty).Mul(decimal.RequireFromString(entry))
					rate := decimal.NewFromInt(1)
					if market == rules.US {
						rate = decimal.NewFromInt(150)
					}
					notional = notional.Mul(rate)
					fees := notional.Mul(terms.BuyInterestAnnual).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(3))
					base := decimal.NewFromInt(1000000)
					pnl := decimal.RequireFromString(exit).Sub(decimal.RequireFromString(entry)).Mul(decimal.RequireFromString(qty)).Mul(rate)
					if i == 0 {
						base = decimal.NewFromInt(2000000)
						pnl = decimal.Zero
						fees = fees.Add(notional.Mul(terms.BorrowFeeAnnual).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(3)))
					}
					want := base.Add(pnl).Sub(fees).Round(0).Div(base).Sub(decimal.NewFromInt(1)).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
					if *d.ReturnPercent != want {
						t.Errorf("account%d hand TWR expected%s actual%s (%s)", i, want, *d.ReturnPercent, signature)
					}
					t.Logf("market%s preaccrue%v account%d total/funding/pnl/TWR %s", market, preaccrue, i, signature)
				}
			}
		})
	}
}

func TestOwnershipAndFailedDepositAtomicity(t *testing.T) {
	st, svc, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	ctx := context.Background()
	other, err := svc.Register(ctx, application.RegisterInput{Email: "contract18-other@example.com", Password: "correct horse battery", Mode: rules.Full})
	if err != nil {
		t.Fatal(err)
	}
	code, body := call(t, ts, auth.Token, "POST", "/api/v1/orders", map[string]string{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "1000", "tif": "DAY", "settlementCurrency": "JPY"}, "c18-owner-open")
	if code != 201 {
		t.Fatal(code, string(body))
	}
	now := st.Now().Add(3 * 24 * time.Hour)
	st.Now = func() time.Time { return now }
	svc.Now = st.Now
	saved := contract18Snapshot(t, st)
	for _, route := range []string{"/api/v1/transfers/preview", "/api/v1/transfers"} {
		code, body := call(t, ts, auth.Token, "POST", route, map[string]any{"fromAccountId": auth.Account.ID, "toAccountId": other.Account.ID, "cash": []map[string]string{{"currency": "JPY", "amount": "1000"}}}, "c18-foreign"+route)
		if code != 404 {
			t.Errorf("foreign account route%s expected404 actual%d %s", route, code, body)
		}
		if contract18Snapshot(t, st) != saved {
			t.Fatal("foreign transfer accrued or changed money state")
		}
	}
	for _, target := range []string{other.Account.ID, auth.Account.ID} {
		amount := "1000"
		if target == auth.Account.ID {
			amount = "1000000000000000"
		}
		code, body := call(t, ts, auth.Token, "POST", "/api/v1/accounts/"+target+"/deposits", map[string]string{"currency": "JPY", "amount": amount}, "c18-reject-"+target)
		if code < 400 {
			t.Errorf("forbidden/cap deposit accepted%d %s", code, body)
		}
		if contract18Snapshot(t, st) != saved {
			t.Fatal("rejected deposit leaked as-of accrual/flow/cash")
		}
	}
	path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
	if code, body := call(t, ts, auth.Token, "POST", path, map[string]string{"currency": "JPY", "amount": "1000"}, "c18-conflict"); code != 200 {
		t.Fatal(code, string(body))
	}
	saved = contract18Snapshot(t, st)
	if code, body := call(t, ts, auth.Token, "POST", path, map[string]string{"currency": "JPY", "amount": "2000"}, "c18-conflict"); code != 409 {
		t.Fatal(code, string(body))
	}
	if contract18Snapshot(t, st) != saved {
		t.Fatal("different payload with used key mutated cash/accrual/flows")
	}
}

// Deterministic crash-boundary simulation: execute exactly the committed
// storage prefix called by DepositWithKey, stop before finishDeposit, reopen,
// and retry through HTTP. This is not a timing-dependent SIGKILL test.
func TestDepositInterruptedAfterDurableCommit(t *testing.T) {
	var control string
	for _, interrupted := range []bool{false, true} {
		st, svc, ts, auth, dbpath := durableSetup(t)
		ctx := context.Background()
		code, body := call(t, ts, auth.Token, "POST", "/api/v1/orders", map[string]string{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "1000", "tif": "DAY", "settlementCurrency": "JPY"}, "c18-crash-open")
		if code != 201 {
			t.Fatal(code, string(body))
		}
		now := st.Now()
		if err := st.UpsertQuote(ctx, storage.Quote{InstrumentID: "JP:7203", Price: decimal.NewFromInt(800), Currency: money.JPY, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
			t.Fatal(err)
		}
		path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
		input := map[string]string{"currency": "JPY", "amount": "100000"}
		if interrupted {
			raw, _ := json.Marshal(input)
			digest := sha256.Sum256(append([]byte("POST\n"+path+"\n"), raw...))
			if _, _, err := st.DepositReceipt(ctx, auth.User.ID, auth.Account.ID, money.Must("100000", money.JPY), &storage.IdemCommand{Key: "c18-crash-deposit", Hash: hex.EncodeToString(digest[:]), Method: "POST", Path: path}); err != nil {
				t.Fatal(err)
			}
			ts.Close()
			st.Close()
			var err error
			st, err = storage.Open(dbpath)
			if err != nil {
				t.Fatal(err)
			}
			st.Now = func() time.Time { return now }
			svc = application.New(st, nil)
			svc.Now = st.Now
			ts = httptest.NewServer(httpapi.New(svc, httpapi.Config{}, nil).Handler())
		}
		code, body = call(t, ts, auth.Token, "POST", path, input, "c18-crash-deposit")
		if code != 200 {
			t.Fatal(code, string(body))
		}
		ps, err := st.MarginPositions(ctx, auth.Account.ID, false)
		if err != nil || len(ps) != 1 {
			t.Fatal(err, ps)
		}
		var cash string
		if err := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, auth.Account.ID).Scan(&cash); err != nil {
			t.Fatal(err)
		}
		signature := "deposit=" + ps[0].DepositJPYS + "/cash=" + cash
		t.Logf("interrupted%v %s", interrupted, signature)
		if !interrupted {
			control = signature
		} else if signature != control {
			t.Errorf("retry must complete deposit top-up after committed command: expected%s actual%s", control, signature)
		}
		ts.Close()
		st.Close()
	}
}
