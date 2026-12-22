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

func rulesMarket(s string) rules.Market {
	if s == "JP" {
		return rules.JP
	}
	return rules.US
}

func (s *Service) Accounts(ctx context.Context, userID string) (AccountsOverview, error) {
	out := AccountsOverview{Accounts: []AccountSummary{}}
	// One transaction: money moving between two accounts is never counted twice.
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		accs, err := s.Store.ListAccountsTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		v, err := s.newValuation(ctx, tx)
		if err != nil {
			return err
		}
		fallback := false
		total, funding := decimal.Zero, decimal.Zero
		for _, a := range accs {
			value, err := s.valueAccountTx(ctx, tx, a)
			if err != nil {
				return err
			}
			out.Accounts = append(out.Accounts, value.summary)
			total = total.Add(value.total)
			funding = funding.Add(value.funding)
			fallback = fallback || value.summary.Valuation.FallbackUsed
		}
		out.TotalAssetsJPY = fmtJPY(total)
		out.TotalFundingJPY = fmtJPY(funding)
		out.TotalInvestmentPNLJPY = fmtJPY(total.Sub(funding))
		out.Valuation = ValuationInfo{AsOf: s.now(), FXRate: v.fx.StringFixed(4), QuoteSource: "provider-cache", FallbackUsed: fallback}
		return nil
	})
	return out, err
}

func (s *Service) AccountDetail(ctx context.Context, userID, accountID string) (AccountDetail, error) {
	var out AccountDetail
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		acc, err := s.Store.AccountOwnedTx(ctx, tx, userID, accountID)
		if errors.Is(err, storage.ErrNotFound) {
			return storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		if err != nil {
			return err
		}
		v, err := s.valueAccountTx(ctx, tx, acc)
		if err != nil {
			return err
		}
		out.AccountSummary, out.Performance = v.summary, v.performance
		if out.Holdings, err = s.holdingViewsTx(ctx, tx, v.holdings); err != nil {
			return err
		}
		if out.MarginPositions, err = s.marginPositionViewsTx(ctx, tx, v.positions); err != nil {
			return err
		}
		if out.ModeHistory, err = s.Store.AccountModesTx(ctx, tx, acc.ID); err != nil {
			return err
		}
		if out.Ledger, err = s.Store.LedgerTx(ctx, tx, acc.ID, 100); err != nil {
			return err
		}
		jpy, err := s.Store.ReservedCashTx(ctx, tx, acc.ID, money.JPY)
		if err != nil {
			return err
		}
		usd, err := s.Store.ReservedCashTx(ctx, tx, acc.ID, money.USD)
		if err != nil {
			return err
		}
		out.ReservedCashJPY, out.ReservedCashUSD = fmtJPY(jpy), usd.StringFixed(2)
		return nil
	})
	if err != nil {
		return AccountDetail{}, err
	}
	return out, nil
}

func (s *Service) CreateAccount(ctx context.Context, userID, name string, mode rules.Mode, amount money.Money) (storage.Account, error) {
	return s.Store.CreateAccount(ctx, userID, name, mode, amount)
}

func (s *Service) CreateAccountWithKey(ctx context.Context, userID, name string, mode rules.Mode, amount money.Money, meta IdemMeta) (storage.Account, error) {
	return s.Store.CreateAccountWithKey(ctx, userID, name, mode, amount,
		&storage.IdemCommand{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
}

func (s *Service) Deposit(ctx context.Context, userID, accountID string, amount money.Money) (AccountSummary, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return AccountSummary{}, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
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
	if err != nil {
		return AccountSummary{}, err
	}
	if !ok {
		return AccountSummary{}, storage.Err("IDEMPOTENCY_NOT_FOUND", "入金結果を確認できません。口座を更新して確認してください", 500)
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

func (s *Service) ChangeMode(ctx context.Context, userID, accountID string, mode rules.Mode) (AccountSummary, error) {
	acc, err := s.Store.SetAccountMode(ctx, userID, accountID, mode)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return AccountSummary{}, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404)
		}
		return AccountSummary{}, err
	}
	s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID, "mode": mode})
	var sum AccountSummary
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		sum, err = s.accountSummaryTx(ctx, tx, acc)
		return err
	})
	return sum, err
}
