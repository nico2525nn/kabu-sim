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

type CashView struct {
	Currency money.Currency `json:"currency"`
	Amount   string         `json:"amount"`
	ValueJPY string         `json:"valueJpy"`
}

type ValuationInfo struct {
	AsOf         time.Time `json:"asOf"`
	FallbackUsed bool      `json:"fallbackUsed"`
	FallbackNote string    `json:"fallbackNote,omitempty"`
	FXRate       string    `json:"fxRate,omitempty"`
	FXAsOf       string    `json:"fxAsOf,omitempty"`
	QuoteSource  string    `json:"quoteSource"`
}

type HoldingView struct {
	storage.Holding
	Price               string  `json:"price"`
	PriceTime           string  `json:"priceTime,omitempty"`
	PriceSource         string  `json:"priceSource"`
	MarketValueNative   string  `json:"marketValueNative"`
	MarketValueJPY      string  `json:"marketValueJpy"`
	UnrealizedNative    string  `json:"unrealizedNative"`
	UnrealizedJPY       string  `json:"unrealizedJpy"`
	UnrealizedPercent   *string `json:"unrealizedPercent"`
	SinceTransferPNLJPY *string `json:"sinceTransferPnlJpy"`
	SellableQuantity    string  `json:"sellableQuantity"`
	FractionalRemainder string  `json:"fractionalRemainder"`
}

type MarginPositionView struct {
	storage.MarginPosition
	CurrentPrice        string  `json:"currentPrice"`
	PriceTime           string  `json:"priceTime,omitempty"`
	PriceSource         string  `json:"priceSource"`
	UnrealizedJPY       string  `json:"unrealizedJpy"`
	EquityJPY           string  `json:"equityJpy"`
	MarketValueJPY      string  `json:"marketValueJpy"`
	SinceTransferPNLJPY *string `json:"sinceTransferPnlJpy"`
	MaintenanceRatio    *string `json:"maintenanceRatio"`
	SellableQuantity    string  `json:"sellableQuantity"`
}

type MarginGroupView struct {
	Market           string  `json:"market"`
	DepositJPY       string  `json:"depositJpy"`
	UnrealizedJPY    string  `json:"unrealizedJpy"`
	AccruedFeesJPY   string  `json:"accruedFeesJpy"`
	GrossExposureJPY string  `json:"grossExposureJpy"`
	EquityJPY        string  `json:"equityJpy"`
	MaintenanceRatio *string `json:"maintenanceRatio"`
	InitialRate      string  `json:"initialRate"`
	MaintenanceRate  string  `json:"maintenanceRate"`
}

type AccountSummary struct {
	storage.Account
	Cash              []CashView          `json:"cash"`
	HoldingsCount     int                 `json:"holdingsCount"`
	HoldingsValueJPY  string              `json:"holdingsValueJpy"`
	HoldingsPNLJPY    string              `json:"holdingsPnlJpy"`
	MarginEquityJPY   string              `json:"marginEquityJpy"`
	MarginGroups      []MarginGroupView   `json:"marginGroups"`
	TotalAssetsJPY    string              `json:"totalAssetsJpy"`
	FundingJPY        string              `json:"fundingJpy"`
	InvestmentPNLJPY  string              `json:"investmentPnlJpy"`
	ReturnPercent     *string             `json:"returnPercent"`
	NegativeEquityJPY string              `json:"negativeEquityJpy"`
	MarginCall        storage.MarginState `json:"marginCall"`
	Valuation         ValuationInfo       `json:"valuation"`
}

type AccountDetail struct {
	AccountSummary
	Holdings        []HoldingView        `json:"holdings"`
	MarginPositions []MarginPositionView `json:"marginPositions"`
	Performance     storage.Performance  `json:"performance"`
	ModeHistory     []map[string]any     `json:"modeHistory"`
	Ledger          []map[string]any     `json:"recentLedger"`
	ReservedCashJPY string               `json:"reservedCashJpy"`
	ReservedCashUSD string               `json:"reservedCashUsd"`
}

type AccountsOverview struct {
	Accounts              []AccountSummary `json:"accounts"`
	TotalAssetsJPY        string           `json:"totalAssetsJpy"`
	TotalFundingJPY       string           `json:"totalFundingJpy"`
	TotalInvestmentPNLJPY string           `json:"totalInvestmentPnlJpy"`
	Valuation             ValuationInfo    `json:"valuation"`
}

type portfolioInputs struct {
	fx        decimal.Decimal
	fxAsOf    time.Time
	fxMissing bool
	quotes    map[string]storage.Quote
}

func (s *Service) loadPortfolioInputs(ctx context.Context, ids []string) (portfolioInputs, error) {
	in := portfolioInputs{fx: decimal.NewFromInt(1), quotes: map[string]storage.Quote{}}
	fx, fxTime, err := s.Store.LatestFX(ctx)
	if err != nil {
		in.fxMissing = true
	} else {
		in.fx, in.fxAsOf = fx, fxTime
	}
	if len(ids) > 0 {
		q, err := s.Store.Quotes(ctx, ids)
		if err != nil {
			return in, err
		}
		in.quotes = q
	}
	return in, nil
}

func (s *Service) buildAccountSummary(ctx context.Context, acc storage.Account, in portfolioInputs, includeDetail bool) (AccountSummary, []HoldingView, []MarginPositionView, error) {
	cash, err := s.Store.CashBalances(ctx, acc.ID)
	if err != nil {
		return AccountSummary{}, nil, nil, err
	}
	holdings, err := s.Store.Holdings(ctx, acc.ID)
	if err != nil {
		return AccountSummary{}, nil, nil, err
	}
	positions, err := s.Store.MarginPositions(ctx, acc.ID, false)
	if err != nil {
		return AccountSummary{}, nil, nil, err
	}
	fallback := false
	asOf := in.fxAsOf
	if asOf.IsZero() {
		asOf = s.now()
	}
	cashViews := []CashView{}
	cashJPY := decimal.Zero
	for _, c := range cash {
		rate := decimal.NewFromInt(1)
		if c.Currency == money.USD {
			rate = in.fx
			fallback = fallback || (in.fxMissing && !c.Amount.IsZero())
		}
		val := c.Amount.Mul(rate).Round(0)
		cashJPY = cashJPY.Add(val)
		cashViews = append(cashViews, CashView{Currency: c.Currency, Amount: c.Amount.StringFixed(c.Currency.Scale()), ValueJPY: val.StringFixed(0)})
	}
	hViews := []HoldingView{}
	holdingsJPY := decimal.Zero
	holdingsPNL := decimal.Zero
	for _, h := range holdings {
		q, ok := in.quotes[h.InstrumentID]
		price := h.AvgCost
		src := "COST_FALLBACK"
		priceTime := ""
		if ok && q.Price.IsPositive() {
			price, src, priceTime = q.Price, "QUOTE", q.MarketTime.Format(time.RFC3339)
			fallback = fallback || q.Stale
			if asOf.IsZero() || q.MarketTime.After(asOf) {
				asOf = q.MarketTime
			}
		} else {
			fallback = true
		}
		rate := decimal.NewFromInt(1)
		if h.Currency == money.USD {
			rate = in.fx
			fallback = fallback || in.fxMissing
		}
		mvNative := h.Quantity.Mul(price)
		mvJPY := mvNative.Mul(rate).Round(0)
		unNative := h.Quantity.Mul(price.Sub(h.AvgCost))
		unJPY := unNative.Mul(rate).Round(0)
		holdingsJPY = holdingsJPY.Add(mvJPY)
		holdingsPNL = holdingsPNL.Add(unJPY)
		var pct *string
		if h.CostBasisNative.IsPositive() {
			p := unNative.Div(h.CostBasisNative).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
			pct = &p
		}
		var since *string
		if h.TransferCount > 0 && h.TransferredValueJPY.IsPositive() && h.TransferredQuantity.IsPositive() {
			transferredValue := price.Mul(h.TransferredQuantity).Mul(rate).Sub(h.TransferredValueJPY).Round(0)
			v := transferredValue.StringFixed(0)
			since = &v
		}
		sellable, _ := s.Store.AvailableHolding(ctx, acc.ID, h.InstrumentID)
		frac := h.Quantity.Sub(h.Quantity.Truncate(0))
		hViews = append(hViews, HoldingView{Holding: h, Price: price.String(), PriceTime: priceTime, PriceSource: src,
			MarketValueNative: mvNative.Round(2).StringFixed(2), MarketValueJPY: fmtJPY(mvJPY), UnrealizedNative: unNative.Round(2).StringFixed(2),
			UnrealizedJPY: fmtJPY(unJPY), UnrealizedPercent: pct, SinceTransferPNLJPY: since, SellableQuantity: sellable.String(),
			FractionalRemainder: frac.String()})
	}
	mViews := []MarginPositionView{}
	marginEquity := decimal.Zero
	groups := map[string]*portfolio.MarginSummary{}
	for _, p := range positions {
		q, ok := in.quotes[p.InstrumentID]
		price := p.EntryPrice
		src := "COST_FALLBACK"
		priceTime := ""
		if ok && q.Price.IsPositive() {
			price, src, priceTime = q.Price, "QUOTE", q.MarketTime.Format(time.RFC3339)
			fallback = fallback || q.Stale
			if q.MarketTime.After(asOf) {
				asOf = q.MarketTime
			}
		} else {
			fallback = true
		}
		rate := decimal.NewFromInt(1)
		if p.Currency == money.USD {
			rate = in.fx
			fallback = fallback || in.fxMissing
		}
		var pnlNative decimal.Decimal
		if p.Side == "SHORT" {
			pnlNative = p.EntryPrice.Sub(price).Mul(p.Quantity)
		} else {
			pnlNative = price.Sub(p.EntryPrice).Mul(p.Quantity)
		}
		pnlJPY := pnlNative.Mul(rate)
		equity := p.DepositJPY.Add(pnlJPY).Sub(p.AccruedInterestJPY).Sub(p.AccruedBorrowJPY)
		marginEquity = marginEquity.Add(equity)
		mv := price.Mul(p.Quantity).Mul(rate)
		var since *string
		if p.TransferCount > 0 {
			v := equity.Sub(p.TransferredValueJPY).Round(0).StringFixed(0)
			since = &v
		}
		g := groups[string(p.Market)]
		if g == nil {
			g = &portfolio.MarginSummary{}
			groups[string(p.Market)] = g
		}
		g.DepositJPY = g.DepositJPY.Add(p.DepositJPY)
		g.AccruedFeesJPY = g.AccruedFeesJPY.Add(p.AccruedInterestJPY).Add(p.AccruedBorrowJPY)
		g.UnrealizedJPY = g.UnrealizedJPY.Add(pnlJPY)
		g.GrossExposureJPY = g.GrossExposureJPY.Add(mv)
		sellable, _ := s.Store.AvailableMarginPosition(ctx, p.ID)
		var mr *string
		if mv.IsPositive() {
			x := equity.Div(mv).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
			mr = &x
		}
		mViews = append(mViews, MarginPositionView{MarginPosition: p, CurrentPrice: price.String(), PriceTime: priceTime, PriceSource: src,
			UnrealizedJPY: fmtJPY(pnlJPY), EquityJPY: fmtJPY(equity), MarketValueJPY: fmtJPY(mv), SinceTransferPNLJPY: since,
			MaintenanceRatio: mr, SellableQuantity: sellable.String()})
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
	funding, err := s.Store.NetFundingJPY(ctx, acc.ID, in.fx)
	if err != nil {
		return AccountSummary{}, nil, nil, err
	}
	pnl := total.Sub(funding)
	perf, err := s.Store.Performance(ctx, acc.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return AccountSummary{}, nil, nil, err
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
	ms, err := s.Store.MarginState(ctx, acc.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return AccountSummary{}, nil, nil, err
	}
	fxAsOf := ""
	if !in.fxAsOf.IsZero() {
		fxAsOf = in.fxAsOf.Format(time.RFC3339)
	}
	sum := AccountSummary{Account: acc, Cash: cashViews, HoldingsCount: len(holdings), HoldingsValueJPY: fmtJPY(holdingsJPY),
		HoldingsPNLJPY: fmtJPY(holdingsPNL), MarginEquityJPY: fmtJPY(marginEquity), MarginGroups: groupViews, TotalAssetsJPY: fmtJPY(total),
		FundingJPY: fmtJPY(funding), InvestmentPNLJPY: fmtJPY(pnl), ReturnPercent: ret, NegativeEquityJPY: ms.NegativeEquityJPYS,
		MarginCall: ms, Valuation: ValuationInfo{AsOf: asOf, FallbackUsed: fallback, FXRate: in.fx.StringFixed(4), FXAsOf: fxAsOf, QuoteSource: "provider-cache"}}
	if fallback {
		sum.Valuation.FallbackNote = "一部の価格または為替は取得できず、取得原価/最終既知値で評価しています。表示は最新価格ではありません。"
	}
	return sum, hViews, mViews, nil
}

func rulesMarket(s string) rules.Market {
	if s == "JP" {
		return rules.JP
	}
	return rules.US
}

func (s *Service) Accounts(ctx context.Context, userID string) (AccountsOverview, error) {
	accs, err := s.Store.ListAccounts(ctx, userID)
	if err != nil {
		return AccountsOverview{}, err
	}
	ids := map[string]bool{}
	for _, a := range accs {
		hs, _ := s.Store.Holdings(ctx, a.ID)
		for _, h := range hs {
			ids[h.InstrumentID] = true
		}
		ps, _ := s.Store.MarginPositions(ctx, a.ID, false)
		for _, p := range ps {
			ids[p.InstrumentID] = true
		}
	}
	idList := make([]string, 0, len(ids))
	for id := range ids {
		idList = append(idList, id)
	}
	in, err := s.loadPortfolioInputs(ctx, idList)
	if err != nil {
		return AccountsOverview{}, err
	}
	out := AccountsOverview{Accounts: []AccountSummary{}}
	fallback := false
	total, funding := decimal.Zero, decimal.Zero
	for _, a := range accs {
		sum, _, _, err := s.buildAccountSummary(ctx, a, in, false)
		if err != nil {
			return AccountsOverview{}, err
		}
		out.Accounts = append(out.Accounts, sum)
		total = total.Add(dec(sum.TotalAssetsJPY))
		funding = funding.Add(dec(sum.FundingJPY))
		fallback = fallback || sum.Valuation.FallbackUsed
	}
	out.TotalAssetsJPY = fmtJPY(total)
	out.TotalFundingJPY = fmtJPY(funding)
	out.TotalInvestmentPNLJPY = fmtJPY(total.Sub(funding))
	out.Valuation = ValuationInfo{AsOf: s.now(), FXRate: in.fx.StringFixed(4), QuoteSource: "provider-cache", FallbackUsed: fallback}
	return out, nil
}

func (s *Service) AccountDetail(ctx context.Context, userID, accountID string) (AccountDetail, error) {
	acc, err := s.Store.AccountOwned(ctx, userID, accountID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return AccountDetail{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		return AccountDetail{}, err
	}
	hs, _ := s.Store.Holdings(ctx, acc.ID)
	ps, _ := s.Store.MarginPositions(ctx, acc.ID, false)
	ids := []string{}
	for _, h := range hs {
		ids = append(ids, h.InstrumentID)
	}
	for _, p := range ps {
		ids = append(ids, p.InstrumentID)
	}
	in, err := s.loadPortfolioInputs(ctx, ids)
	if err != nil {
		return AccountDetail{}, err
	}
	sum, hv, mv, err := s.buildAccountSummary(ctx, acc, in, true)
	if err != nil {
		return AccountDetail{}, err
	}
	perf, _ := s.Store.Performance(ctx, acc.ID)
	modes, _ := s.Store.AccountModes(ctx, acc.ID)
	ledger, _ := s.Store.Ledger(ctx, acc.ID, 100)
	rcJPY, rcUSD := "0", "0"
	_ = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		a, _ := s.Store.ReservedCashTx(ctx, tx, acc.ID, money.JPY)
		b, _ := s.Store.ReservedCashTx(ctx, tx, acc.ID, money.USD)
		rcJPY, rcUSD = fmtJPY(a), b.StringFixed(2)
		return nil
	})
	return AccountDetail{AccountSummary: sum, Holdings: hv, MarginPositions: mv, Performance: perf, ModeHistory: modes,
		Ledger: ledger, ReservedCashJPY: rcJPY, ReservedCashUSD: rcUSD}, nil
}

func (s *Service) CreateAccount(ctx context.Context, userID, name string, mode rules.Mode, amount money.Money) (storage.Account, error) {
	return s.Store.CreateAccount(ctx, userID, name, mode, amount)
}

func (s *Service) Deposit(ctx context.Context, userID, accountID string, amount money.Money) (AccountSummary, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return AccountSummary{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
	}
	body, err := s.Store.DepositReceipt(ctx, userID, accountID, amount)
	if err != nil {
		return AccountSummary{}, err
	}
	var wrapped struct {
		Account AccountSummary `json:"account"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return AccountSummary{}, err
	}
	sum := wrapped.Account
	s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID})
	return sum, nil
}

func (s *Service) DepositWithKey(ctx context.Context, userID, accountID string, amount money.Money, key, hash, method, path string) (AccountSummary, error) {
	acc, replay, err := s.Store.DepositIdem(ctx, userID, accountID, amount, key, hash, method, path)
	if err != nil {
		return AccountSummary{}, err
	}
	rec, ok, err := s.Store.Idempotency(ctx, userID, key)
	if err != nil || !ok {
		return AccountSummary{}, storage.Err("IDEMPOTENCY_NOT_FOUND", "deposit response is unavailable", 500)
	}
	var wrapped struct {
		Account AccountSummary `json:"account"`
	}
	if err := json.Unmarshal([]byte(rec.ResponseBody), &wrapped); err != nil {
		return AccountSummary{}, err
	}
	sum := wrapped.Account
	if sum.ID == "" {
		sum.Account = acc
	}
	if !replay {
		s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID})
	}
	return sum, nil
}

func (s *Service) finishDeposit(ctx context.Context, userID, accountID string, amount money.Money, replay bool) (AccountSummary, error) {
	if eq, _, eerr := s.Store.Equity(ctx, accountID); eerr == nil && !eq.IsNegative() {
		_ = s.Store.SetNegativeEquity(ctx, accountID, decimal.Zero)
	}
	acc, _ := s.Store.AccountOwned(ctx, userID, accountID)
	if !replay {
		depositJPY := amount.Amount
		if amount.Currency == money.USD {
			if fx, _, ferr := s.Store.LatestFX(ctx); ferr == nil {
				depositJPY = amount.Amount.Mul(fx)
			}
		}
		_ = s.topUpFromDeposit(ctx, acc, depositJPY.Round(0))
	}
	in, err := s.loadPortfolioInputs(ctx, nil)
	if err != nil {
		return AccountSummary{}, err
	}
	sum, _, _, err := s.buildAccountSummary(ctx, acc, in, false)
	if !replay {
		s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID})
	}
	return sum, err
}

func (s *Service) ChangeMode(ctx context.Context, userID, accountID string, mode rules.Mode) (AccountSummary, error) {
	acc, err := s.Store.SetAccountMode(ctx, userID, accountID, mode)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return AccountSummary{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		return AccountSummary{}, err
	}
	in, _ := s.loadPortfolioInputs(ctx, nil)
	sum, _, _, err := s.buildAccountSummary(ctx, acc, in, false)
	s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID, "mode": mode})
	return sum, err
}
