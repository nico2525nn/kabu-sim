package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

func contract19State(t *testing.T, st *storage.Store) string {
	t.Helper()
	var out bytes.Buffer
	for _, table := range []string{"cash_balances", "margin_positions", "margin_accrual_events", "margin_collateral_events", "margin_states", "account_performance", "performance_flow_events", "ledger_entries", "transfers", "transfer_items", "orders", "fills", "idempotency_keys", "audit_sequence"} {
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
func contract19Margin(t *testing.T, st *storage.Store, ts *httptest.Server, auth application.AuthResult) {
	t.Helper()
	code, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", map[string]string{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "1000", "tif": "DAY", "settlementCurrency": "JPY"}, "c19-open")
	if code != 201 {
		t.Fatal(code, string(b))
	}
	contract19Quote(t, st, "800")
}
func contract19Quote(t *testing.T, st *storage.Store, price string) {
	t.Helper()
	now := st.Now()
	if err := st.UpsertQuote(context.Background(), storage.Quote{InstrumentID: "JP:7203", Price: decimal.RequireFromString(price), Currency: money.JPY, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
}
func contract19Count(t *testing.T, st *storage.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func TestFinalizerRollbackRetry(t *testing.T) {
	for _, stage := range []string{"collateral-event", "negative-reset", "after-complete-summary", "save-durable-body", "receipt-after-complete-summary"} {
		t.Run(stage, func(t *testing.T) {
			st, svc, ts, auth, _ := durableSetup(t)
			defer st.Close()
			defer ts.Close()
			contract19Margin(t, st, ts, auth)
			now := st.Now().Add(72 * time.Hour)
			st.Now = func() time.Time { return now }
			svc.Now = st.Now
			contract19Quote(t, st, "800")
			if err := st.SetNegativeEquity(context.Background(), auth.Account.ID, decimal.NewFromInt(123)); err != nil {
				t.Fatal(err)
			}
			original := st.DepositFinalize
			var trigger string
			switch stage {
			case "collateral-event":
				trigger = `CREATE TRIGGER c19_fail BEFORE INSERT ON margin_collateral_events BEGIN SELECT RAISE(ABORT,'c19 collateral fail'); END`
			case "negative-reset":
				trigger = `CREATE TRIGGER c19_fail BEFORE UPDATE ON margin_states BEGIN SELECT RAISE(ABORT,'c19 negative fail'); END`
			case "save-durable-body":
				trigger = `CREATE TRIGGER c19_fail BEFORE INSERT ON idempotency_keys WHEN NEW.key='c19-fail' BEGIN SELECT RAISE(ABORT,'c19 durable fail'); END`
			default:
				st.DepositFinalize = func(ctx context.Context, tx *sql.Tx, a storage.Account, m money.Money) ([]byte, error) {
					if _, err := original(ctx, tx, a, m); err != nil {
						return nil, err
					}
					return nil, errors.New("c19 after complete summary")
				}
			}
			if trigger != "" {
				if _, err := st.DB.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			}
			before := contract19State(t, st)
			path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
			input := map[string]string{"currency": "JPY", "amount": "100000"}
			if stage == "receipt-after-complete-summary" {
				if _, err := svc.Deposit(context.Background(), auth.User.ID, auth.Account.ID, money.Must("100000", money.JPY), nil); err == nil {
					t.Fatal("expected receipt error actual nil")
				}
			} else if code, b := call(t, ts, auth.Token, "POST", path, input, "c19-fail"); code != 500 {
				t.Fatalf("expected500 actual%d %s", code, b)
			}
			if after := contract19State(t, st); after != before {
				t.Fatal("expected zero financial/audit/idempotency mutation actual changed state")
			}
			st.DepositFinalize = original
			if trigger != "" {
				if _, err := st.DB.Exec("DROP TRIGGER c19_fail"); err != nil {
					t.Fatal(err)
				}
			}
			if code, b := call(t, ts, auth.Token, "POST", path, input, "c19-fail"); code != 200 {
				t.Fatalf("expected same-key retry200 actual%d %s", code, b)
			}
			n := contract19Count(t, st, `SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind='DEPOSIT'`, auth.Account.ID)
			if n != 1 {
				t.Fatalf("expected one successful deposit actual%d", n)
			}
			n = contract19Count(t, st, `SELECT COUNT(*) FROM margin_collateral_events WHERE account_id=?`, auth.Account.ID)
			if n != 1 {
				t.Fatalf("expected one collateral allocation actual%d", n)
			}
			t.Log("expected failure=500/receipt error, unchanged financial state, same-key retry=200, one deposit + one topup; actual matched")
		})
	}
}
func TestOldKeyAfterRestartAndLaterCommands(t *testing.T) {
	st, svc, ts, auth, dbpath := durableSetup(t)
	contract19Margin(t, st, ts, auth)
	path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
	input := map[string]string{"currency": "JPY", "amount": "100000"}
	code, first := call(t, ts, auth.Token, "POST", path, input, "c19-original")
	if code != 200 {
		t.Fatal(code, string(first))
	}
	var deposit, cash string
	if err := st.DB.QueryRow(`SELECT deposit_jpy FROM margin_positions WHERE account_id=?`, auth.Account.ID).Scan(&deposit); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, auth.Account.ID).Scan(&cash); err != nil {
		t.Fatal(err)
	}
	if deposit != "360000" || cash != "1740000" {
		t.Fatalf("expected deposit360000 cash1740000 actual deposit%s cash%s", deposit, cash)
	}
	now := st.Now().Add(72 * time.Hour)
	st.Now = func() time.Time { return now }
	svc.Now = st.Now
	contract19Quote(t, st, "900")
	code, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", map[string]string{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "CASH", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": "JPY"}, "c19-latertrade")
	if code != 201 {
		t.Fatal(code, string(b))
	}
	if code, b = call(t, ts, auth.Token, "POST", path, map[string]string{"currency": "JPY", "amount": "20000"}, "c19-laterdeposit"); code != 200 {
		t.Fatal(code, string(b))
	}
	before := contract19State(t, st)
	ts.Close()
	st.Close()
	var err error
	st, err = storage.Open(dbpath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Now = func() time.Time { return now }
	svc = application.New(st, nil)
	svc.Now = st.Now
	ts = httptest.NewServer(httpapi.New(svc, httpapi.Config{}, nil).Handler())
	defer ts.Close()
	code, replayed := call(t, ts, auth.Token, "POST", path, input, "c19-original")
	if code != 200 {
		t.Fatal(code, string(replayed))
	}
	if !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replayed)) {
		t.Fatalf("expected complete original JSON body after restart actual changed first=%s replay=%s", first, replayed)
	}
	if contract19State(t, st) != before {
		t.Fatal("expected old-key replay zero mutation actual state changed")
	}
	t.Logf("expected original JSON unchanged and no financial mutation after trade/quote/later deposit/restart; actual matched. wireExact=%v firstBytes=%d replayBytes=%d firstFinalByte=%q replayFinalByte=%q", bytes.Equal(first, replayed), len(first), len(replayed), first[len(first)-1], replayed[len(replayed)-1])
}
func TestConcurrentAndAdjacentControls(t *testing.T) {
	st, svc, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	contract19Margin(t, st, ts, auth)
	path := "/api/v1/accounts/" + auth.Account.ID + "/deposits"
	input := map[string]string{"currency": "JPY", "amount": "100000"}
	// Distinct middleware locks force the durable transaction to resolve the race.
	ts2 := httptest.NewServer(httpapi.New(svc, httpapi.Config{}, nil).Handler())
	defer ts2.Close()
	type result struct {
		status int
		body   []byte
		err    error
	}
	ch := make(chan result, 12)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			server := ts
			if i%2 == 1 {
				server = ts2
			}
			raw, _ := json.Marshal(input)
			req, _ := http.NewRequest("POST", server.URL+path, bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer "+auth.Token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "c19-concurrent")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				ch <- result{err: err}
				return
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			ch <- result{resp.StatusCode, b, err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(ch)
	var first []byte
	for r := range ch {
		if r.err != nil || r.status != 200 {
			t.Fatalf("expected concurrent200 actual%d %s %v", r.status, r.body, r.err)
		}
		if first == nil {
			first = r.body
		}
		if !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(r.body)) {
			t.Fatal("expected all concurrent complete JSON identical actual different")
		}
	}
	n := contract19Count(t, st, `SELECT COUNT(*) FROM margin_collateral_events WHERE account_id=?`, auth.Account.ID)
	if n != 1 {
		t.Fatalf("expected one concurrent topup actual%d", n)
	}
	n = contract19Count(t, st, `SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind='DEPOSIT'`, auth.Account.ID)
	if n != 1 {
		t.Fatalf("expected one concurrent deposit actual%d", n)
	}
	other, err := svc.Register(context.Background(), application.RegisterInput{Email: "c19-other@example.com", Password: "correct horse battery", Mode: rules.Full})
	if err != nil {
		t.Fatal(err)
	}
	before := contract19State(t, st)
	for _, control := range []struct {
		name, path, raw, key string
		want                 int
	}{{"foreign", "/api/v1/accounts/" + other.Account.ID + "/deposits", `{"currency":"JPY","amount":"1000"}`, "c19-foreign", 404}, {"unknown-field", path, `{"currency":"JPY","amount":"1000","surprise":1}`, "c19-bad", 400}, {"malformed", path, `{"currency":"JPY","amount":`, "c19-bad", 400}, {"zero", path, `{"currency":"JPY","amount":"0"}`, "c19-bad", 400}, {"negative", path, `{"currency":"JPY","amount":"-1"}`, "c19-bad", 400}, {"key-conflict", path, `{"currency":"JPY","amount":"1"}`, "c19-concurrent", 409}} {
		req, _ := http.NewRequest("POST", ts.URL+control.path, bytes.NewBufferString(control.raw))
		req.Header.Set("Authorization", "Bearer "+auth.Token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", control.key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != control.want {
			t.Errorf("%s expected%d actual%d %s", control.name, control.want, resp.StatusCode, b)
		}
		if contract19State(t, st) != before {
			t.Fatalf("%s expected zero mutation actual changed", control.name)
		}
	}
	if code, b := call(t, ts, auth.Token, "POST", path, map[string]string{"currency": "JPY", "amount": "1"}, "c19-bad"); code != 200 {
		t.Fatalf("expected rejected-key reuse200 actual%d %s", code, b)
	}
	t.Log("expected 12 concurrent responses200 across two server locks, original topup/deposit each once; foreign404 + malformed/unknown/zero/negative400 + conflict409 no mutation; rejected-key corrected retry200; actual matched")
}
