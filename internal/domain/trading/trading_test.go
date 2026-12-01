package trading_test

import (
	"testing"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

func baseEasy(side trading.Side, amount string, price string) trading.EstimateInput {
	r := rules.Current()
	return trading.EstimateInput{
		Request: trading.Request{Market: rules.JP, Currency: money.JPY, Side: side, Product: rules.Cash, Effect: rules.Open,
			Type: trading.Market, AmountJPY: decimal.RequireFromString(amount), Mode: rules.Easy, SettlementCurrency: money.JPY},
		Price: decimal.RequireFromString(price), FX: decimal.NewFromInt(150), FeePolicy: r.Fees, MarginTerms: r.JP.Margin,
		AvailableCash: money.Must("2000000", money.JPY), AvailableQuantity: decimal.NewFromInt(100), IsEasy: true, MarketOpen: false,
	}
}

func TestEasyAmountBuy(t *testing.T) {
	in := baseEasy(trading.Buy, "100000", "3384")
	out, err := trading.EstimateOrder(in)
	if err != nil {
		t.Fatal(err)
	}
	if !out.CanSubmit {
		t.Fatalf("expected submit, reasons=%v", out.Reasons)
	}
	if !out.Quantity.Equal(decimal.RequireFromString("29.550827")) {
		t.Fatalf("qty %s", out.Quantity)
	}
	if !out.TotalJPY.Amount.Equal(decimal.NewFromInt(100000)) {
		t.Fatalf("total %s", out.TotalJPY.Amount)
	}
	if !out.RequiredCash.Amount.Equal(decimal.NewFromInt(100000)) {
		t.Fatalf("required %s", out.RequiredCash.Amount)
	}
}

func TestEasyMinimumAndSellAll(t *testing.T) {
	in := baseEasy(trading.Buy, "999", "3384")
	out, _ := trading.EstimateOrder(in)
	if out.CanSubmit {
		t.Fatal("amount below 1,000 must be rejected")
	}
	in = baseEasy(trading.Sell, "0", "3384")
	in.Request.Quantity = decimal.NewFromInt(100)
	in.Request.AmountJPY = decimal.NewFromInt(100)
	in.AvailableQuantity = decimal.NewFromInt(100)
	out, _ = trading.EstimateOrder(in)
	if !out.CanSubmit || !out.Quantity.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("sell all: %+v", out)
	}
}

func TestEasyExactCorporateRemainderBelowOrderPrecision(t *testing.T) {
	in := baseEasy(trading.Sell, "0", "1000000000")
	in.Request.Quantity = decimal.RequireFromString("0.000000001")
	in.AvailableQuantity = in.Request.Quantity
	out, err := trading.EstimateOrder(in)
	if err != nil || !out.CanSubmit || !out.Quantity.Equal(in.Request.Quantity) || !out.TotalJPY.Amount.Equal(decimal.NewFromInt(1)) {
		t.Fatalf("exact corporate remainder must not round to zero: %+v err=%v", out, err)
	}
}

func TestUSJPYSettlementEstimate(t *testing.T) {
	r := rules.Current()
	in := trading.EstimateInput{
		Request: trading.Request{Market: rules.US, Currency: money.USD, Side: trading.Buy, Product: rules.Cash, Effect: rules.Open,
			Type: trading.Market, Quantity: decimal.NewFromInt(10), Mode: rules.Full, SettlementCurrency: money.JPY},
		Price: decimal.RequireFromString("358.54"), FX: decimal.NewFromInt(150), FeePolicy: r.Fees, MarginTerms: r.US.Margin,
		AvailableCash: money.Must("2000000", money.JPY), IsEasy: false, MarketOpen: true,
	}
	out, err := trading.EstimateOrder(in)
	if err != nil {
		t.Fatal(err)
	}
	if !out.CanSubmit {
		t.Fatalf("reasons %v", out.Reasons)
	}
	// gross 3585.40 + 0.495% fee 17.75 -> 3603.15 USD at 150.25 = 541,373 JPY,
	// plus 5% market buffer rounded to yen.
	if out.RequiredCash.Currency != money.JPY {
		t.Fatalf("want JPY reservation, got %s", out.RequiredCash.Currency)
	}
	if out.RequiredCash.Amount.LessThan(decimal.NewFromInt(540000)) {
		t.Fatalf("unexpected required cash %s", out.RequiredCash.Amount)
	}
	if out.Commission.Amount.IsZero() {
		t.Fatal("US cash commission must be non-zero")
	}
}

func TestMarginDepositMinimum(t *testing.T) {
	r := rules.Current()
	in := trading.EstimateInput{
		Request: trading.Request{Market: rules.JP, Currency: money.JPY, Side: trading.Buy, Product: rules.Margin, Effect: rules.Open,
			Type: trading.Market, Quantity: decimal.NewFromInt(100), Mode: rules.Full, SettlementCurrency: money.JPY},
		Price: decimal.NewFromInt(1000), FX: decimal.NewFromInt(150), FeePolicy: r.Fees, MarginTerms: r.JP.Margin,
		AvailableCash: money.Must("2000000", money.JPY), IsEasy: false, MarketOpen: true,
	}
	out, _ := trading.EstimateOrder(in)
	if !out.MarginDepositJPY.Amount.Equal(decimal.NewFromInt(300000)) {
		t.Fatalf("deposit %s", out.MarginDepositJPY.Amount)
	}
	in.AvailableCash = money.Must("100000", money.JPY)
	out, _ = trading.EstimateOrder(in)
	if out.CanSubmit {
		t.Fatal("must reject insufficient margin deposit")
	}
}

func TestFillable(t *testing.T) {
	req := trading.Request{Side: trading.Buy, Type: trading.Limit, LimitPrice: decimal.NewFromInt(100)}
	if ok, p := trading.Fillable(req, decimal.NewFromInt(99)); !ok || !p.Equal(decimal.NewFromInt(99)) {
		t.Fatal("buy limit should fill at better quote")
	}
	if ok, _ := trading.Fillable(req, decimal.NewFromInt(101)); ok {
		t.Fatal("buy limit above quote must not fill")
	}
	req = trading.Request{Side: trading.Sell, Type: trading.Stop, StopPrice: decimal.NewFromInt(90)}
	if ok, _ := trading.Fillable(req, decimal.NewFromInt(90)); !ok {
		t.Fatal("sell stop should trigger")
	}
	if !trading.OCOAmbiguous(trading.Sell, decimal.NewFromInt(90), decimal.NewFromInt(110), decimal.NewFromInt(112), decimal.NewFromInt(88)) {
		t.Fatal("bar spanning both OCO legs must be ambiguous")
	}
}
