package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"testing"
	"time"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
)

func postMarginOpen(t *testing.T, body []byte) storage.Fill {
	t.Helper()
	var out struct {
		Fills []storage.Fill `json:"fills"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Fills) != 1 {
		t.Fatalf("open fill: %s %v", body, err)
	}
	return out.Fills[0]
}

func TestMarginMinimumEstimateVsActual(t *testing.T) {
	st, _, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": "JPY"}
	if c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-first"); c != 201 {
		t.Fatalf("first %d %s", c, b)
	}
	cash := func() string {
		var a string
		if e := st.DB.QueryRow(`SELECT amount FROM cash_balances WHERE account_id=? AND currency='JPY'`, auth.Account.ID).Scan(&a); e != nil {
			t.Fatal(e)
		}
		return a
	}
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
	var est application.OrderEstimate
	_ = json.Unmarshal(b, &est)
	if c != 200 {
		t.Fatalf("estimate %d %s", c, b)
	}
	before := cash()
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-second")
	if c != 201 {
		t.Fatalf("second %d %s", c, b)
	}
	var deposit string
	f := postMarginOpen(t, b)
	if e := st.DB.QueryRow(`SELECT deposit_jpy FROM margin_positions WHERE id=?`, f.MarginPositionID).Scan(&deposit); e != nil {
		t.Fatal(e)
	}
	t.Logf("OBSERVED second same-price margin order: preview required=%sJPY deposit=%sJPY; actual position deposit=%sJPY; cash %s -> %s", est.RequiredCash, est.MarginDepositJPY, deposit, before, cash())
	if est.RequiredCash != deposit {
		t.Errorf("preview must reflect actual account-level minimum: preview %s actual %s", est.RequiredCash, deposit)
	}
}

func TestMarginMinimumBlocksAffordableSecondOrder(t *testing.T) {
	st, _, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/accounts", map[string]string{"name": "350k", "mode": "FULL", "initialFunds": "350000", "currency": "JPY"}, "")
	if c != 201 {
		t.Fatalf("create %d %s", c, b)
	}
	var made struct {
		Account storage.Account `json:"account"`
	}
	_ = json.Unmarshal(b, &made)
	cmd := map[string]any{"accountId": made.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": "JPY"}
	if c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-low-first"); c != 201 {
		t.Fatalf("first %d %s", c, b)
	}
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
	var est application.OrderEstimate
	_ = json.Unmarshal(b, &est)
	if c != 200 {
		t.Fatalf("estimate %d %s", c, b)
	}
	t.Logf("OBSERVED existing deposit=300000, second notional=100000, additional deposit should be30000; available=%s required=%s canSubmit=%v", est.AvailableCash, est.RequiredCash, est.CanSubmit)
	if !est.CanSubmit {
		t.Errorf("affordable 30000JPY additional margin is blocked by repeated minimum: %s", b)
	}
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-low-second")
	if c != 201 {
		t.Errorf("affordable second order expected201 actual%d %s", c, b)
	}
}

func TestWrongSideMarginCloseFills(t *testing.T) {
	st, _, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": "JPY"}
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-side-open")
	if c != 201 {
		t.Fatalf("open %d %s", c, b)
	}
	pos := postMarginOpen(t, b).MarginPositionID
	cmd["effect"] = "CLOSE"
	cmd["marginPositionId"] = pos
	cmd["type"] = "LIMIT"
	cmd["limitPrice"] = "1100"
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders/estimate", cmd, "")
	t.Logf("OBSERVED BUY CLOSE of LONG estimate=%d %s", c, b)
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-side-close")
	var out struct {
		Orders []storage.Order `json:"orders"`
		Fills  []storage.Fill  `json:"fills"`
	}
	_ = json.Unmarshal(b, &out)
	t.Logf("OBSERVED BUY CLOSE LONG limit1100 quote1000 status=%d fills=%d body=%s", c, len(out.Fills), b)
	var status string
	if e := st.DB.QueryRow(`SELECT status FROM margin_positions WHERE id=?`, pos).Scan(&status); e != nil {
		t.Fatal(e)
	}
	if c == 201 {
		t.Errorf("BUY cannot close LONG: rejected expected; actual position=%s, fills=%d", status, len(out.Fills))
	}
}

func TestMarginFillFXDescribesAppliedConversion(t *testing.T) {
	st, svc, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	svc.Now = st.Now
	_, err := st.UpsertInstrument(ctx, storage.Instrument{ID: "US:R15", Market: rules.US, Exchange: "NMS", LocalSymbol: "R15", ProviderSymbol: "R15", Name: "Probe", Currency: money.USD, QuoteType: "EQUITY", LotSize: decimal.NewFromInt(1), Active: true})
	if err != nil {
		t.Fatal(err)
	}
	for id, price := range map[string]string{"US:R15": "100.13", "FX:USDJPY": "150"} {
		if e := st.UpsertQuote(ctx, storage.Quote{InstrumentID: id, Price: decimal.RequireFromString(price), Currency: money.USD, MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); e != nil {
			t.Fatal(e)
		}
	}
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "US:R15", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "DAY", "settlementCurrency": "JPY"}
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-fx-margin")
	if c != 201 {
		t.Fatalf("open %d %s", c, b)
	}
	f := postMarginOpen(t, b)
	var posFX, deposit string
	if e := st.DB.QueryRow(`SELECT fx_rate_open,deposit_jpy FROM margin_positions WHERE id=?`, f.MarginPositionID).Scan(&posFX, &deposit); e != nil {
		t.Fatal(e)
	}
	t.Logf("OBSERVED margin fill reported FX=%s; actual position FX=%s; actual settled notional=%s; deposit=%s", f.FXRateS, posFX, f.SettledAmountJPYS, deposit)
	if f.FXRateS != posFX {
		t.Errorf("fill's applied FX must equal actual margin conversion, reported%s applied%s", f.FXRateS, posFX)
	}
}

func TestSpecifiedLotTransferAndCloseControl(t *testing.T) {
	st, svc, ts, auth, _ := durableSetup(t)
	defer st.Close()
	defer ts.Close()
	ctx := context.Background()
	cmd := map[string]any{"accountId": auth.Account.ID, "instrumentId": "JP:7203", "side": "BUY", "product": "MARGIN", "effect": "OPEN", "type": "MARKET", "quantity": "100", "tif": "GTC", "settlementCurrency": "JPY"}
	c, b := call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-lot-one")
	if c != 201 {
		t.Fatal(c, string(b))
	}
	one := postMarginOpen(t, b).MarginPositionID
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-lot-two")
	if c != 201 {
		t.Fatal(c, string(b))
	}
	two := postMarginOpen(t, b).MarginPositionID
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/accounts", map[string]string{"name": "easy-dest", "mode": "EASY", "initialFunds": "2000000", "currency": "JPY"}, "")
	if c != 201 {
		t.Fatal(c, string(b))
	}
	var dest struct {
		Account storage.Account `json:"account"`
	}
	_ = json.Unmarshal(b, &dest)
	cmd["effect"] = "CLOSE"
	cmd["side"] = "SELL"
	cmd["type"] = "LIMIT"
	cmd["limitPrice"] = "1200"
	cmd["marginPositionId"] = two
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/orders", cmd, "r15-lot-close")
	if c != 201 {
		t.Fatal(c, string(b))
	}
	var closed struct {
		Orders []storage.Order `json:"orders"`
	}
	_ = json.Unmarshal(b, &closed)
	closeID := closed.Orders[0].ID
	move := map[string]any{"fromAccountId": auth.Account.ID, "toAccountId": dest.Account.ID, "margin": []map[string]string{{"positionId": two, "quantity": "100"}}}
	c, b = call(t, ts, auth.Token, "POST", "/api/v1/transfers/preview", move, "")
	if c != 200 {
		t.Fatal(c, string(b))
	}
	t.Logf("TRANSFER preview=%s", b)
	c, first := call(t, ts, auth.Token, "POST", "/api/v1/transfers", move, "r15-lot-transfer")
	if c != 201 && c != 200 {
		t.Fatal(c, string(first))
	}
	c, replay := call(t, ts, auth.Token, "POST", "/api/v1/transfers", move, "r15-lot-transfer")
	if !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(replay)) {
		t.Fatal("replay mismatch", c, string(replay))
	}
	var owner, quantity, status string
	if e := st.DB.QueryRow(`SELECT account_id,quantity,status FROM margin_positions WHERE id=?`, one).Scan(&owner, &quantity, &status); e != nil {
		t.Fatal(e)
	}
	if owner != auth.Account.ID || quantity != "100" || status != "OPEN" {
		t.Fatalf("untargeted lot changed %s %s %s", owner, quantity, status)
	}
	var orderOwner, orderPos string
	if e := st.DB.QueryRow(`SELECT account_id,margin_position_id FROM orders WHERE id=?`, closeID).Scan(&orderOwner, &orderPos); e != nil {
		t.Fatal(e)
	}
	if orderOwner != dest.Account.ID {
		t.Fatalf("order did not follow position: %s", orderOwner)
	}
	q := storage.Quote{InstrumentID: "JP:7203", Price: decimal.NewFromInt(1200), Currency: money.JPY, MarketTime: st.Now().Add(time.Second), ProviderTime: st.Now().Add(time.Second), ReceivedAt: st.Now().Add(time.Second), Source: "test", PriceBasis: "TRADED"}
	if e := st.UpsertQuote(ctx, q, "{}"); e != nil {
		t.Fatal(e)
	}
	now := q.ReceivedAt
	st.Now = func() time.Time { return now }
	svc.Now = st.Now
	if e := svc.EvaluateQuote(ctx, q.InstrumentID, q); e != nil {
		t.Fatal(e)
	}
	c, b = call(t, ts, auth.Token, "GET", "/api/v1/orders/"+closeID, nil, "")
	if c != 200 {
		t.Fatal(c, string(b))
	}
	var result struct {
		Order storage.Order  `json:"order"`
		Fills []storage.Fill `json:"fills"`
	}
	_ = json.Unmarshal(b, &result)
	if result.Order.Status != "FILLED" || len(result.Fills) != 1 || result.Fills[0].AccountID != dest.Account.ID {
		t.Fatalf("wrong transferred lot close %s", b)
	}
	if e := st.DB.QueryRow(`SELECT quantity,status FROM margin_positions WHERE id=?`, one).Scan(&quantity, &status); e != nil {
		t.Fatal(e)
	}
	if quantity != "100" || status != "OPEN" {
		t.Fatalf("untargeted source lot closed %s %s", quantity, status)
	}
	var dbPosition string
	if e := st.DB.QueryRow(`SELECT margin_position_id FROM fills WHERE order_id=?`, closeID).Scan(&dbPosition); e != nil {
		t.Fatal(e)
	}
	if dbPosition != orderPos {
		t.Fatalf("wrong lot persisted: expected %s got %s", orderPos, dbPosition)
	}
	t.Log("PASS explicit second lot+GTC close transfers to EASY; original first lot remains; replay does not duplicate; selected destination lot fills")
	if result.Fills[0].MarginPositionID != dbPosition {
		t.Errorf("persisted fill target %s is absent in GET fill: %q", dbPosition, result.Fills[0].MarginPositionID)
	}
}
