package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/portfolio"
	"kabu-sim/internal/domain/rules"
)

// finalizeDepositTx is installed on the Store and runs inside the same
// financial transaction as DepositTx. It performs the collateral top-up,
// negative-equity reset and complete AccountSummary snapshot before the
// durable idempotency body is saved.
func (s *Service) finalizeDepositTx(ctx context.Context, tx *sql.Tx, acc storage.Account, amount money.Money) ([]byte, error) {
	depositJPY := amount.Amount
	if amount.Currency == money.USD {
		if fx, _, err := s.Store.LatestFXTx(ctx, tx); err == nil {
			depositJPY = amount.Amount.Mul(fx)
		}
	}
	if err := s.topUpFromDepositTx(ctx, tx, acc, depositJPY.Round(0)); err != nil {
		return nil, err
	}
	if eq, _, err := s.Store.EquityTx(ctx, tx, acc.ID); err == nil && !eq.IsNegative() {
		if err := s.Store.SetNegativeEquityTx(ctx, tx, acc.ID, decimal.Zero); err != nil {
			return nil, err
		}
	}
	sum, err := s.buildAccountSummaryTx(ctx, tx, acc)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{"account": sum})
	if err != nil {
		return nil, err
	}
	// HTTP writeJSON uses Encoder.Encode, including its trailing newline.
	// Persist that exact representation for both first delivery and replay.
	return append(body, '\n'), nil
}

func (s *Service) topUpFromDepositTx(ctx context.Context, tx *sql.Tx, acc storage.Account, depositJPY decimal.Decimal) error {
	positions, err := s.Store.MarginPositionsTx(ctx, tx, acc.ID)
	if err != nil || len(positions) == 0 {
		return err
	}
	ids := []string{}
	for _, p := range positions {
		ids = append(ids, p.InstrumentID)
	}
	qs, err := s.Store.QuotesTx(ctx, tx, ids)
	if err != nil {
		return err
	}
	fx, _ := s.Store.FXRateTx(ctx, tx)
	budget := depositJPY
	for _, mk := range []rules.Market{rules.JP, rules.US} {
		var legs []portfolio.MarginLeg
		for _, p := range positions {
			if p.Market != mk {
				continue
			}
			q, ok := qs[p.InstrumentID]
			if !ok {
				continue
			}
			rate := decimal.NewFromInt(1)
			if p.Currency == money.USD {
				rate = fx
			}
			legs = append(legs, portfolio.MarginLeg{Side: p.Side, Quantity: p.Quantity, EntryPrice: p.EntryPrice, CurrentPrice: q.Price, FX: rate, DepositJPY: p.DepositJPY, AccruedFeesJPY: p.AccruedInterestJPY.Add(p.AccruedBorrowJPY), Market: string(p.Market)})
		}
		if len(legs) == 0 {
			continue
		}
		sum := portfolio.MarginValue(legs)
		profile := s.Rules
		for _, p := range positions {
			if p.Market == mk && p.RuleVersion != "" {
				if pf, perr := s.Store.RuleProfileTx(ctx, tx, p.RuleVersion); perr == nil {
					profile = pf
				}
				break
			}
		}
		terms := profile.ByMarket(mk).Margin
		if sum.MaintenanceRatio.LessThan(terms.MaintenanceRate) {
			required := terms.MaintenanceRate.Mul(sum.GrossExposureJPY).Sub(sum.EquityJPY)
			allocated, aerr := s.topUpMarginTx(ctx, tx, acc, mk, required, budget, positions, qs, fx)
			if aerr != nil {
				return aerr
			}
			budget = budget.Sub(allocated)
			if !budget.IsPositive() {
				break
			}
		}
	}
	return nil
}

func (s *Service) topUpMarginTx(ctx context.Context, tx *sql.Tx, acc storage.Account, market rules.Market, required, maxAmount decimal.Decimal,
	positions []storage.MarginPosition, qs map[string]storage.Quote, fx decimal.Decimal) (decimal.Decimal, error) {
	if !required.IsPositive() {
		return decimal.Zero, nil
	}
	available, err := s.Store.AvailableCashTx(ctx, tx, acc.ID, money.JPY)
	if err != nil {
		return decimal.Zero, err
	}
	if !available.IsPositive() {
		return decimal.Zero, nil
	}
	allocate := decimal.Min(decimal.Min(required, available), maxAmount)
	if !allocate.IsPositive() {
		return decimal.Zero, nil
	}
	type weight struct {
		p storage.MarginPosition
		w decimal.Decimal
	}
	weights := []weight{}
	totalWeight := decimal.Zero
	for _, p := range positions {
		if p.Market != market || p.Status != "OPEN" {
			continue
		}
		q, ok := qs[p.InstrumentID]
		if !ok {
			continue
		}
		rate := decimal.NewFromInt(1)
		if p.Currency == money.USD {
			rate = fx
		}
		w := q.Price.Mul(p.Quantity).Mul(rate)
		weights = append(weights, weight{p: p, w: w})
		totalWeight = totalWeight.Add(w)
	}
	if !totalWeight.IsPositive() {
		return decimal.Zero, nil
	}
	remaining := allocate
	for i, item := range weights {
		part := allocate.Mul(item.w).Div(totalWeight).Round(0)
		if i == len(weights)-1 {
			part = remaining
		}
		part = decimal.Min(part, remaining)
		if part.IsZero() {
			continue
		}
		p, err := s.Store.MarginPositionTx(ctx, tx, item.p.ID)
		if err != nil {
			return decimal.Zero, err
		}
		p.DepositJPY = p.DepositJPY.Add(part)
		if p.TransferCount > 0 {
			p.TransferredValueJPY = p.TransferredValueJPY.Add(part)
		}
		if err := s.Store.UpdateMarginPositionTx(ctx, tx, p); err != nil {
			return decimal.Zero, err
		}
		if err := s.Store.AddCashTx(ctx, tx, acc.ID, money.JPY, part.Neg(), "MARGIN_COLLATERAL", p.ID); err != nil {
			return decimal.Zero, err
		}
		seq, err := s.Store.NextAuditSeqTx(ctx, tx)
		if err != nil {
			return decimal.Zero, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO margin_collateral_events(id,position_id,account_id,amount_jpy,ref_id,operation_seq,event_at) VALUES(?,?,?,?,?,?,?)`,
			storage.NewID("mce"), p.ID, acc.ID, part.String(), "margin_collateral", seq, s.now().Format(time.RFC3339Nano)); err != nil {
			return decimal.Zero, err
		}
		remaining = remaining.Sub(part)
	}
	return allocate.Sub(remaining), nil
}

func (s *Service) buildAccountSummaryTx(ctx context.Context, tx *sql.Tx, acc storage.Account) (AccountSummary, error) {
	cash, err := s.Store.CashBalancesTx(ctx, tx, acc.ID)
	if err != nil {
		return AccountSummary{}, err
	}
	holdings, err := s.Store.HoldingsTx(ctx, tx, acc.ID)
	if err != nil {
		return AccountSummary{}, err
	}
	positions, err := s.Store.MarginPositionsTx(ctx, tx, acc.ID)
	if err != nil {
		return AccountSummary{}, err
	}
	ids := map[string]bool{}
	for _, h := range holdings {
		ids[h.InstrumentID] = true
	}
	for _, p := range positions {
		ids[p.InstrumentID] = true
	}
	idList := []string{}
	for id := range ids {
		idList = append(idList, id)
	}
	quotes, err := s.Store.QuotesTx(ctx, tx, idList)
	if err != nil {
		return AccountSummary{}, err
	}
	fx, fxAt, ferr := s.Store.LatestFXTx(ctx, tx)
	if ferr != nil {
		fx, fxAt = decimal.NewFromInt(1), time.Time{}
	}
	fallback := false
	asOf := fxAt
	if asOf.IsZero() {
		asOf = s.now()
	}
	cashViews := []CashView{}
	cashJPY := decimal.Zero
	for _, c := range cash {
		rate := decimal.NewFromInt(1)
		if c.Currency == money.USD {
			rate = fx
			fallback = fallback || (ferr != nil && !c.Amount.IsZero())
		}
		val := c.Amount.Mul(rate).Round(0)
		cashJPY = cashJPY.Add(val)
		cashViews = append(cashViews, CashView{Currency: c.Currency, Amount: c.Amount.StringFixed(c.Currency.Scale()), ValueJPY: val.StringFixed(0)})
	}
	holdingsJPY, holdingsPNL := decimal.Zero, decimal.Zero
	for _, h := range holdings {
		price := h.AvgCost
		if q, ok := quotes[h.InstrumentID]; ok && q.Price.IsPositive() {
			price = q.Price
			fallback = fallback || q.Stale
			if q.MarketTime.After(asOf) {
				asOf = q.MarketTime
			}
		} else {
			fallback = true
		}
		rate := decimal.NewFromInt(1)
		if h.Currency == money.USD {
			rate = fx
			fallback = fallback || ferr != nil
		}
		holdingsJPY = holdingsJPY.Add(h.Quantity.Mul(price).Mul(rate).Round(0))
		holdingsPNL = holdingsPNL.Add(h.Quantity.Mul(price.Sub(h.AvgCost)).Mul(rate).Round(0))
	}
	marginEquity := decimal.Zero
	groups := map[string]*portfolio.MarginSummary{}
	for _, p := range positions {
		price := p.EntryPrice
		if q, ok := quotes[p.InstrumentID]; ok && q.Price.IsPositive() {
			price = q.Price
			fallback = fallback || q.Stale
			if q.MarketTime.After(asOf) {
				asOf = q.MarketTime
			}
		} else {
			fallback = true
		}
		rate := decimal.NewFromInt(1)
		if p.Currency == money.USD {
			rate = fx
			fallback = fallback || ferr != nil
		}
		pnlNative := price.Sub(p.EntryPrice).Mul(p.Quantity)
		if p.Side == "SHORT" {
			pnlNative = p.EntryPrice.Sub(price).Mul(p.Quantity)
		}
		pnlJPY := pnlNative.Mul(rate)
		equity := p.DepositJPY.Add(pnlJPY).Sub(p.AccruedInterestJPY).Sub(p.AccruedBorrowJPY)
		marginEquity = marginEquity.Add(equity)
		g := groups[string(p.Market)]
		if g == nil {
			g = &portfolio.MarginSummary{}
			groups[string(p.Market)] = g
		}
		g.DepositJPY = g.DepositJPY.Add(p.DepositJPY)
		g.AccruedFeesJPY = g.AccruedFeesJPY.Add(p.AccruedInterestJPY).Add(p.AccruedBorrowJPY)
		g.UnrealizedJPY = g.UnrealizedJPY.Add(pnlJPY)
		g.GrossExposureJPY = g.GrossExposureJPY.Add(price.Mul(p.Quantity).Mul(rate))
	}
	groupViews := []MarginGroupView{}
	for _, mk := range []string{"JP", "US"} {
		g := groups[mk]
		if g == nil {
			continue
		}
		totalEquity := g.DepositJPY.Add(g.UnrealizedJPY).Sub(g.AccruedFeesJPY)
		var ratio *string
		if g.GrossExposureJPY.IsPositive() {
			x := totalEquity.Div(g.GrossExposureJPY).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
			ratio = &x
		}
		terms := s.Rules.ByMarket(rulesMarket(mk)).Margin
		groupViews = append(groupViews, MarginGroupView{Market: mk, DepositJPY: fmtJPY(g.DepositJPY), UnrealizedJPY: fmtJPY(g.UnrealizedJPY),
			AccruedFeesJPY: fmtJPY(g.AccruedFeesJPY), GrossExposureJPY: fmtJPY(g.GrossExposureJPY), EquityJPY: fmtJPY(totalEquity),
			MaintenanceRatio: ratio, InitialRate: terms.InitialRate.Mul(decimal.NewFromInt(100)).StringFixed(2),
			MaintenanceRate: terms.MaintenanceRate.Mul(decimal.NewFromInt(100)).StringFixed(2)})
	}
	total := cashJPY.Add(holdingsJPY).Add(marginEquity).Round(0)
	funding, err := s.Store.NetFundingJPYTx(ctx, tx, acc.ID, fx)
	if err != nil {
		return AccountSummary{}, err
	}
	pnl := total.Sub(funding)
	perf, err := s.Store.PerformanceTx(ctx, tx, acc.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return AccountSummary{}, err
	}
	perfReturn, perfOK := portfolio.ReturnFactor(perf.CumulativeFactor, perf.BaseEquityJPY, total)
	if !perf.CumulativeFactor.IsPositive() {
		perfReturn, perfOK = portfolio.ReturnFactor(decimal.NewFromInt(1), perf.BaseEquityJPY, total)
	}
	var ret *string
	if pct, ok := portfolio.Percent(perfReturn, perfOK); ok {
		x := pct.StringFixed(2)
		ret = &x
	}
	ms, err := s.Store.MarginStateTx(ctx, tx, acc.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return AccountSummary{}, err
	}
	fxAsOf := ""
	if !fxAt.IsZero() {
		fxAsOf = fxAt.Format(time.RFC3339)
	}
	sum := AccountSummary{Account: acc, Cash: cashViews, HoldingsCount: len(holdings), HoldingsValueJPY: fmtJPY(holdingsJPY),
		HoldingsPNLJPY: fmtJPY(holdingsPNL), MarginEquityJPY: fmtJPY(marginEquity), MarginGroups: groupViews, TotalAssetsJPY: fmtJPY(total),
		FundingJPY: fmtJPY(funding), InvestmentPNLJPY: fmtJPY(pnl), ReturnPercent: ret, NegativeEquityJPY: ms.NegativeEquityJPYS,
		MarginCall: ms, Valuation: ValuationInfo{AsOf: asOf, FallbackUsed: fallback, FXRate: fx.StringFixed(4), FXAsOf: fxAsOf, QuoteSource: "provider-cache"}}
	if fallback {
		sum.Valuation.FallbackNote = "一部の価格または為替は取得できず、取得原価/最終既知値で評価しています。表示は最新価格ではありません。"
	}
	return sum, nil
}
