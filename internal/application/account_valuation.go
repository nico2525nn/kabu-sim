package application

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/portfolio"
)

// This file is the only place an account is valued for display. The home list,
// the account page, a deposit receipt and the daily history all read the same
// numbers from it, inside the caller's transaction.

// valuation holds the prices one account is valued with and notes whether any
// of them was a stand-in.
type valuation struct {
	fx       decimal.Decimal
	fxKnown  bool
	fxAsOf   time.Time
	quotes   map[string]storage.Quote
	asOf     time.Time
	fallback bool
}

func (s *Service) newValuation(ctx context.Context, tx *sql.Tx) (*valuation, error) {
	fx, at, err := s.Store.LatestFXTx(ctx, tx)
	if storage.FXUnavailable(err) {
		// Dollars show at face value and the summary says so (fallbackUsed).
		return &valuation{fx: decimal.NewFromInt(1), asOf: s.now()}, nil
	}
	if err != nil {
		return nil, err
	}
	v := &valuation{fx: fx, fxKnown: true, fxAsOf: at, asOf: at}
	if v.asOf.IsZero() {
		v.asOf = s.now()
	}
	return v, nil
}

func (v *valuation) rate(ccy money.Currency) decimal.Decimal {
	if ccy != money.USD {
		return decimal.NewFromInt(1)
	}
	v.fallback = v.fallback || !v.fxKnown
	return v.fx
}

type usedPrice struct {
	value  decimal.Decimal
	source string
	time   string
}

// price is the latest quote, or cost when the instrument has none.
func (v *valuation) price(instrumentID string, cost decimal.Decimal) usedPrice {
	q, ok := v.quotes[instrumentID]
	if !ok || !q.Price.IsPositive() {
		v.fallback = true
		return usedPrice{value: cost, source: "COST_FALLBACK"}
	}
	v.fallback = v.fallback || q.Stale
	if q.MarketTime.After(v.asOf) {
		v.asOf = q.MarketTime
	}
	return usedPrice{value: q.Price, source: "QUOTE", time: q.MarketTime.Format(time.RFC3339)}
}

type valuedHolding struct {
	storage.Holding
	price                  usedPrice
	rate                   decimal.Decimal
	valueNative, pnlNative decimal.Decimal
	valueJPY, pnlJPY       decimal.Decimal
}

type valuedPosition struct {
	storage.MarginPosition
	price                    usedPrice
	valueJPY, pnlJPY, equity decimal.Decimal
}

type accountValue struct {
	summary     AccountSummary
	performance storage.Performance
	holdings    []valuedHolding
	positions   []valuedPosition
	// Whole yen, exactly as the summary shows them.
	total, funding, cash, spot, margin decimal.Decimal
}

func (s *Service) accountSummaryTx(ctx context.Context, tx *sql.Tx, acc storage.Account) (AccountSummary, error) {
	v, err := s.valueAccountTx(ctx, tx, acc)
	return v.summary, err
}

func (s *Service) valueAccountTx(ctx context.Context, tx *sql.Tx, acc storage.Account) (accountValue, error) {
	cash, err := s.Store.CashBalancesTx(ctx, tx, acc.ID)
	if err != nil {
		return accountValue{}, err
	}
	holdings, err := s.Store.HoldingsTx(ctx, tx, acc.ID)
	if err != nil {
		return accountValue{}, err
	}
	positions, err := s.Store.MarginPositionsTx(ctx, tx, acc.ID)
	if err != nil {
		return accountValue{}, err
	}
	v, err := s.newValuation(ctx, tx)
	if err != nil {
		return accountValue{}, err
	}
	ids := make([]string, 0, len(holdings)+len(positions))
	for _, h := range holdings {
		ids = append(ids, h.InstrumentID)
	}
	for _, p := range positions {
		ids = append(ids, p.InstrumentID)
	}
	if v.quotes, err = s.Store.QuotesTx(ctx, tx, ids); err != nil {
		return accountValue{}, err
	}

	var out accountValue
	cashViews := []CashView{}
	cashJPY := decimal.Zero
	for _, c := range cash {
		value := decimal.Zero
		if !c.Amount.IsZero() {
			value = c.Amount.Mul(v.rate(c.Currency)).Round(0)
		}
		cashJPY = cashJPY.Add(value)
		cashViews = append(cashViews, CashView{Currency: c.Currency, Amount: c.Amount.StringFixed(c.Currency.Scale()), ValueJPY: value.StringFixed(0)})
	}
	holdingsJPY, holdingsPNL := decimal.Zero, decimal.Zero
	for _, h := range holdings {
		x := valuedHolding{Holding: h, price: v.price(h.InstrumentID, h.AvgCost), rate: v.rate(h.Currency)}
		x.valueNative = h.Quantity.Mul(x.price.value)
		x.pnlNative = h.Quantity.Mul(x.price.value.Sub(h.AvgCost))
		x.valueJPY = x.valueNative.Mul(x.rate).Round(0)
		x.pnlJPY = x.pnlNative.Mul(x.rate).Round(0)
		holdingsJPY = holdingsJPY.Add(x.valueJPY)
		holdingsPNL = holdingsPNL.Add(x.pnlJPY)
		out.holdings = append(out.holdings, x)
	}
	marginEquity := decimal.Zero
	groups := map[string]*portfolio.MarginSummary{}
	for _, p := range positions {
		x := valuedPosition{MarginPosition: p, price: v.price(p.InstrumentID, p.EntryPrice)}
		rate := v.rate(p.Currency)
		pnl := x.price.value.Sub(p.EntryPrice).Mul(p.Quantity)
		if p.Side == "SHORT" {
			pnl = pnl.Neg()
		}
		fees := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY)
		x.pnlJPY = pnl.Mul(rate)
		x.valueJPY = x.price.value.Mul(p.Quantity).Mul(rate)
		x.equity = p.DepositJPY.Add(x.pnlJPY).Sub(fees)
		marginEquity = marginEquity.Add(x.equity)
		g := groups[string(p.Market)]
		if g == nil {
			g = &portfolio.MarginSummary{}
			groups[string(p.Market)] = g
		}
		g.DepositJPY = g.DepositJPY.Add(p.DepositJPY)
		g.AccruedFeesJPY = g.AccruedFeesJPY.Add(fees)
		g.UnrealizedJPY = g.UnrealizedJPY.Add(x.pnlJPY)
		g.GrossExposureJPY = g.GrossExposureJPY.Add(x.valueJPY)
		out.positions = append(out.positions, x)
	}
	total := cashJPY.Add(holdingsJPY).Add(marginEquity).Round(0)
	funding, err := s.Store.NetFundingJPYTx(ctx, tx, acc.ID, v.fx)
	if err != nil {
		return accountValue{}, err
	}
	perf, err := s.Store.PerformanceTx(ctx, tx, acc.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return accountValue{}, err
	}
	state, err := s.Store.MarginStateTx(ctx, tx, acc.ID)
	if err != nil {
		return accountValue{}, err
	}
	out.performance = perf
	out.total, out.funding, out.cash, out.spot, out.margin = total, funding, cashJPY, holdingsJPY, marginEquity.Round(0)
	out.summary = AccountSummary{Account: acc, Cash: cashViews, HoldingsCount: len(holdings), HoldingsValueJPY: fmtJPY(holdingsJPY),
		HoldingsPNLJPY: fmtJPY(holdingsPNL), MarginEquityJPY: fmtJPY(marginEquity), MarginGroups: s.marginGroupViews(groups), TotalAssetsJPY: fmtJPY(total),
		FundingJPY: fmtJPY(funding), InvestmentPNLJPY: fmtJPY(total.Sub(funding)), ReturnPercent: returnPercent(perf, total),
		NegativeEquityJPY: state.NegativeEquityJPYS, MarginCall: state,
		Valuation: ValuationInfo{AsOf: v.asOf, FallbackUsed: v.fallback, FXRate: v.fx.StringFixed(4), QuoteSource: "provider-cache"}}
	if !v.fxAsOf.IsZero() {
		out.summary.Valuation.FXAsOf = v.fxAsOf.Format(time.RFC3339)
	}
	if v.fallback {
		out.summary.Valuation.FallbackNote = "一部の価格または為替は取得できず、取得原価/最終既知値で評価しています。表示は最新価格ではありません。"
	}
	return out, nil
}

func returnPercent(perf storage.Performance, total decimal.Decimal) *string {
	factor := perf.CumulativeFactor
	if !factor.IsPositive() {
		factor = decimal.NewFromInt(1)
	}
	value, ok := portfolio.ReturnFactor(factor, perf.BaseEquityJPY, total)
	pct, ok := portfolio.Percent(value, ok)
	if !ok {
		return nil
	}
	x := pct.StringFixed(2)
	return &x
}

// percentOf is nil when whole is not positive, so no ratio is shown.
func percentOf(part, whole decimal.Decimal) *string {
	if !whole.IsPositive() {
		return nil
	}
	x := part.Div(whole).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
	return &x
}

func (s *Service) marginGroupViews(groups map[string]*portfolio.MarginSummary) []MarginGroupView {
	out := []MarginGroupView{}
	for _, mk := range []string{"JP", "US"} {
		g := groups[mk]
		if g == nil {
			continue
		}
		equity := g.DepositJPY.Add(g.UnrealizedJPY).Sub(g.AccruedFeesJPY)
		terms := s.Rules.ByMarket(rulesMarket(mk)).Margin
		out = append(out, MarginGroupView{Market: mk, DepositJPY: fmtJPY(g.DepositJPY), UnrealizedJPY: fmtJPY(g.UnrealizedJPY),
			AccruedFeesJPY: fmtJPY(g.AccruedFeesJPY), GrossExposureJPY: fmtJPY(g.GrossExposureJPY), EquityJPY: fmtJPY(equity),
			MaintenanceRatio: percentOf(equity, g.GrossExposureJPY), InitialRate: terms.InitialRate.Mul(decimal.NewFromInt(100)).StringFixed(2),
			MaintenanceRate: terms.MaintenanceRate.Mul(decimal.NewFromInt(100)).StringFixed(2)})
	}
	return out
}

func (s *Service) holdingViewsTx(ctx context.Context, tx *sql.Tx, holdings []valuedHolding) ([]HoldingView, error) {
	out := []HoldingView{}
	for _, h := range holdings {
		sellable, err := s.Store.AvailableHoldingTx(ctx, tx, h.AccountID, h.InstrumentID)
		if err != nil {
			return nil, err
		}
		var since *string
		if h.TransferCount > 0 && h.TransferredValueJPY.IsPositive() && h.TransferredQuantity.IsPositive() {
			x := h.price.value.Mul(h.TransferredQuantity).Mul(h.rate).Sub(h.TransferredValueJPY).StringFixed(0)
			since = &x
		}
		out = append(out, HoldingView{Holding: h.Holding, Price: h.price.value.String(), PriceTime: h.price.time, PriceSource: h.price.source,
			MarketValueNative: h.valueNative.StringFixed(2), MarketValueJPY: fmtJPY(h.valueJPY), UnrealizedNative: h.pnlNative.StringFixed(2),
			UnrealizedJPY: fmtJPY(h.pnlJPY), UnrealizedPercent: percentOf(h.pnlNative, h.CostBasisNative), SinceTransferPNLJPY: since,
			SellableQuantity: sellable.String(), FractionalRemainder: h.Quantity.Sub(h.Quantity.Truncate(0)).String()})
	}
	return out, nil
}

func (s *Service) marginPositionViewsTx(ctx context.Context, tx *sql.Tx, positions []valuedPosition) ([]MarginPositionView, error) {
	out := []MarginPositionView{}
	for _, p := range positions {
		reserved, err := s.Store.ReservedPositionTx(ctx, tx, p.ID)
		if err != nil {
			return nil, err
		}
		var since *string
		if p.TransferCount > 0 {
			x := p.equity.Sub(p.TransferredValueJPY).StringFixed(0)
			since = &x
		}
		out = append(out, MarginPositionView{MarginPosition: p.MarginPosition, CurrentPrice: p.price.value.String(), PriceTime: p.price.time,
			PriceSource: p.price.source, UnrealizedJPY: fmtJPY(p.pnlJPY), EquityJPY: fmtJPY(p.equity), MarketValueJPY: fmtJPY(p.valueJPY),
			SinceTransferPNLJPY: since, MaintenanceRatio: percentOf(p.equity, p.valueJPY), SellableQuantity: p.Quantity.Sub(reserved).String()})
	}
	return out, nil
}
