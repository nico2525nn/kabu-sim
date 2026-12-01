package money_test

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/portfolio"
	"kabu-sim/internal/domain/rules"
)

func TestFXDirectionAndRounding(t *testing.T) {
	fx, err := money.ParseFX("USD", "JPY", "150")
	if err != nil {
		t.Fatal(err)
	}
	usd := money.Must("100", money.USD)
	jpy, err := fx.Convert(usd, money.JPY)
	if err != nil {
		t.Fatal(err)
	}
	if !jpy.Amount.Equal(decimal.NewFromInt(15000)) {
		t.Fatalf("want 15000, got %s", jpy.Amount)
	}
	back, err := fx.Convert(jpy, money.USD)
	if err != nil || !back.Amount.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("roundtrip: %v %s", err, back.Amount)
	}
	if _, err := fx.Convert(jpy, money.JPY); err != nil {
		t.Fatal("same currency should pass")
	}
}

func TestSpreadAndFeePolicy(t *testing.T) {
	r := rules.Current()
	buy := r.Fees.BuyUSD(decimal.NewFromInt(150))
	sell := r.Fees.SellUSD(decimal.NewFromInt(150))
	if !buy.Equal(decimal.RequireFromString("150.25")) || !sell.Equal(decimal.RequireFromString("149.75")) {
		t.Fatalf("unexpected rates buy=%s sell=%s", buy, sell)
	}
	gross := money.Must("1000", money.USD)
	fee := r.Fees.Compute(rules.US, rules.Cash, "BUY", gross)
	if !fee.Total.Amount.Equal(decimal.RequireFromString("4.95")) {
		t.Fatalf("US cash fee: %s", fee.Total.Amount)
	}
	capped := r.Fees.Compute(rules.US, rules.Cash, "BUY", money.Must("100000", money.USD))
	if !capped.Total.Amount.Equal(decimal.NewFromInt(22)) {
		t.Fatalf("fee cap: %s", capped.Total.Amount)
	}
	margin := r.Fees.Compute(rules.US, rules.Margin, "SELL", gross)
	if !margin.Commission.IsZero() || !margin.SECFee.Amount.Equal(decimal.RequireFromString("0.0206")) {
		t.Fatalf("US margin sell fee: %+v", margin)
	}
}

func TestTickSizesAndSessions(t *testing.T) {
	if _, err := money.PriceTick("JP", "3385"); err != nil {
		t.Fatal(err)
	}
	if _, err := money.PriceTick("JP", "3385.5"); err == nil {
		t.Fatal("expected JP tick rejection")
	}
	if _, err := money.PriceTick("US", "358.54"); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Tokyo")
	// Monday 2026-11-30 10:00 JST, a JP session.
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, loc)
	if open, _, _, _ := rules.Current().SessionAt(rules.JP, now); !open {
		t.Fatal("expected JP open")
	}
	if open, _, _, _ := rules.Current().SessionAt(rules.JP, now.Add(2*time.Hour)); open {
		t.Fatal("expected JP lunch break closed")
	}
	closeAt, err := rules.Current().NextSessionClose(rules.JP, now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 30, 15, 30, 0, 0, loc).UTC()
	if !closeAt.Equal(want) {
		t.Fatalf("close %s want %s", closeAt, want)
	}
	// Saturday -> Monday close.
	sat := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	closeAt, _ = rules.Current().NextSessionClose(rules.JP, sat)
	if !closeAt.Equal(want) {
		t.Fatalf("weekend close %s want %s", closeAt, want)
	}
}

func TestTWRIgnoresFunding(t *testing.T) {
	factor := decimal.NewFromInt(1)
	base := decimal.NewFromInt(2000000)
	// Equity rises 10% before a deposit.
	before := decimal.NewFromInt(2200000)
	after := before.Add(decimal.NewFromInt(1000000))
	factor, base = portfolio.ApplyExternalFlow(factor, base, before, decimal.NewFromInt(1000000), after)
	nowEquity := after.Add(decimal.NewFromInt(320000))
	got, ok := portfolio.ReturnFactor(factor, base, nowEquity)
	if !ok {
		t.Fatal("expected valid factor")
	}
	want := decimal.RequireFromString("1.21") // 1.10 * (3.52/3.2)
	if got.Round(4).String() != want.Round(4).String() {
		t.Fatalf("factor %s want %s", got, want)
	}
	if _, ok := portfolio.ReturnFactor(factor, base, decimal.NewFromInt(-1)); ok {
		t.Fatal("negative equity must not produce a percentage")
	}
}
