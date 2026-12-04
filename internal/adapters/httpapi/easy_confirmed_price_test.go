package httpapi_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/shopspring/decimal"

	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/money"
)

// A confirmed easy command carries the reviewed price. A fresh submit after
// the quote moved is rejected (4xx, so clients return to a new review), but
// a retry of the same accepted command must still replay its original fill.
func TestEasyConfirmedPriceRejectsMovesButReplaysAcceptedCommand(t *testing.T) {
	f, _ := newUSRemainderFixture(t)
	command := map[string]any{"accountId": f.accountID, "instrumentId": "US:AAPL", "side": "BUY", "type": "easy", "amountJpy": "10000", "settlementCurrency": "JPY"}
	code, b := call(t, f.ts, f.token, "POST", "/api/v1/orders/estimate", command, "")
	if code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	var est application.OrderEstimate
	_ = json.Unmarshal(b, &est)
	command["expectedPrice"], command["expectedFxRate"] = est.Price, est.FXRate
	code, b = call(t, f.ts, f.token, "POST", "/api/v1/orders/easy", command, "confirmed-1")
	if code != 201 {
		t.Fatalf("confirmed command: %d %s", code, b)
	}
	var first struct {
		Fill storage.Fill `json:"fill"`
	}
	_ = json.Unmarshal(b, &first)
	if first.Fill.QuantityS != est.Quantity {
		t.Fatalf("filled %s, confirmed %s", first.Fill.QuantityS, est.Quantity)
	}

	now := f.store.Now()
	if err := f.store.UpsertQuote(context.Background(), storage.Quote{InstrumentID: "US:AAPL", Price: decimal.NewFromInt(105), Currency: money.USD,
		MarketTime: now, ProviderTime: now, ReceivedAt: now, Source: "test", PriceBasis: "TRADED"}, "{}"); err != nil {
		t.Fatal(err)
	}
	code, b = call(t, f.ts, f.token, "POST", "/api/v1/orders/easy", command, "confirmed-1")
	var replay struct {
		Fill storage.Fill `json:"fill"`
	}
	_ = json.Unmarshal(b, &replay)
	if code != 201 || replay.Fill.ID != first.Fill.ID {
		t.Fatalf("retry of accepted command must replay: %d %s", code, b)
	}
	code, b = call(t, f.ts, f.token, "POST", "/api/v1/orders/easy", command, "confirmed-2")
	var apiErr struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &apiErr)
	if code != 409 || apiErr.Error.Code != "PRICE_CHANGED" {
		t.Fatalf("new submit at a moved price: %d %s", code, b)
	}
}
