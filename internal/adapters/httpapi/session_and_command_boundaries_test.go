// Copy temporarily into internal/adapters/httpapi, run go test ./internal/adapters/httpapi -run TestReview -v -count=1, then remove.
package httpapi_test

import (
	"bufio"
	"context"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type cancelWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelWriter) WriteHeader(status int) { w.cancel(); w.ResponseRecorder.WriteHeader(status) }
func reviewSetup(t *testing.T) (*storage.Store, *application.Service, *httpapi.Server, application.AuthResult) {
	t.Helper()
	st, e := storage.Open(t.TempDir() + "/db")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { st.Close() })
	svc := application.New(st, nil)
	svc.BcryptCost = 4
	res, e := svc.Register(context.Background(), application.RegisterInput{Email: "a@example.com", Password: "long enough password"})
	if e != nil {
		t.Fatal(e)
	}
	return st, svc, httpapi.New(svc, httpapi.Config{}, nil), res
}
func TestDisconnectIdempotency(t *testing.T) {
	st, _, server, res := reviewSetup(t)
	body := `{"amount":"1000","currency":"JPY"}`
	path := "/api/v1/accounts/" + res.Account.ID + "/deposits"
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+res.Token)
	req.Header.Set("Idempotency-Key", "same")
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	req = req.WithContext(ctx)
	server.Handler().ServeHTTP(&cancelWriter{httptest.NewRecorder(), cancel}, req)
	_, saved, e := st.Idempotency(context.Background(), res.User.ID, "same")
	if e != nil {
		t.Fatal(e)
	}
	req = httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+res.Token)
	req.Header.Set("Idempotency-Key", "same")
	rr := httptest.NewRecorder()
	server.Handler().ServeHTTP(rr, req)
	var amount string
	e = st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, res.Account.ID).Scan(&amount)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("saved=%v retry=%d balance=%s", saved, rr.Code, amount)
	if amount != "2001000" {
		t.Errorf("deposit replayed after disconnect: %s", amount)
	}
}
func TestLoginAcceptsCrossOriginSimpleForm(t *testing.T) {
	_, _, server, _ := reviewSetup(t)
	req := httptest.NewRequest("POST", "http://legit.test/api/v1/auth/login", strings.NewReader(`{"email":"a@example.com","password":"long enough password","pad":"="}`+"\r\n"))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", "https://attacker.test")
	rr := httptest.NewRecorder()
	server.Handler().ServeHTTP(rr, req)
	t.Logf("cross-origin text/plain login=%d cookies=%d", rr.Code, len(rr.Result().Cookies()))
	if rr.Code == 200 {
		t.Error("cross-origin simple-form login accepted")
	}
}
func TestSSESurvivesRevocation(t *testing.T) {
	st, svc, server, res := reviewSetup(t)
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+res.Token)
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	for {
		s, e := reader.ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if s == "\n" {
			break
		}
	}
	if e = st.RevokeSession(context.Background(), res.User.ID, res.Session.ID); e != nil {
		t.Fatal(e)
	}
	svc.PublishUser(res.User.ID, "private-test", map[string]any{"secret": "after-revoke"})
	for {
		s, e := reader.ReadString('\n')
		if e != nil {
			break
		}
		if strings.Contains(s, "after-revoke") {
			t.Error("revoked session still receives private event")
			break
		}
	}
}
func TestSubscriptionStarvation(t *testing.T) {
	st, _, _, res := reviewSetup(t)
	ctx := context.Background()
	for i := 0; i < 201; i++ {
		name := decimal.NewFromInt(int64(i)).StringFixed(0)
		in, e := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:" + name, ProviderSymbol: name, LocalSymbol: name, Market: rules.US, Exchange: "NMS", Name: name, Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
		if e != nil {
			t.Fatal(e)
		}
		if e = st.AddWatch(ctx, res.User.ID, in.ID); e != nil {
			t.Fatal(e)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		ids, _, _, e := st.SubscriptionSelection(ctx, 200)
		if e != nil {
			t.Fatal(e)
		}
		for _, id := range ids {
			seen[id] = true
		}
	}
	t.Logf("covered=%d/201", len(seen))
	if len(seen) < 201 {
		t.Error("subscriptions permanently excluded")
	}
}
func TestQuoteOrdering(t *testing.T) {
	st, _, _, _ := reviewSetup(t)
	ctx := context.Background()
	in, e := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:AAPL", ProviderSymbol: "AAPL", LocalSymbol: "AAPL", Market: rules.US, Exchange: "NMS", Name: "Apple", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1)})
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	q := storage.Quote{InstrumentID: in.ID, Price: decimal.NewFromInt(100), Currency: money.USD, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "fixture", PriceBasis: "TRADED"}
	if e = st.UpsertQuote(ctx, q, `{}`); e != nil {
		t.Fatal(e)
	}
	q.Price = decimal.NewFromInt(50)
	q.MarketTime = now.Add(-time.Hour)
	q.ReceivedAt = now.Add(time.Second)
	if e = st.UpsertQuote(ctx, q, `{}`); e != nil {
		t.Fatal(e)
	}
	got, e := st.Quote(ctx, in.ID)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("latest=%s at=%s", got.Price, got.MarketTime)
	if !got.Price.Equal(decimal.NewFromInt(100)) {
		t.Error("older quote replaced latest")
	}
}
