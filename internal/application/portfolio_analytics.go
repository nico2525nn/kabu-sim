package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
)

var portfolioZone = time.FixedZone("JST", 9*60*60)

type PortfolioHistoryPoint struct {
	Date             string `json:"date"`
	TotalAssetsJPY   string `json:"totalAssetsJpy"`
	FundingJPY       string `json:"fundingJpy"`
	InvestmentPNLJPY string `json:"investmentPnlJpy"`
	Quality          string `json:"quality"`
}

type PortfolioAllocation struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	ValueJPY string `json:"valueJpy"`
}

type PortfolioAnalytics struct {
	AsOf            time.Time                   `json:"asOf"`
	History         []PortfolioHistoryPoint     `json:"history"`
	Activity        []storage.PortfolioActivity `json:"activity"`
	Allocation      []PortfolioAllocation       `json:"allocation"`
	LastCompleteDay string                      `json:"lastCompleteDay,omitempty"`
}

func (s *Service) PortfolioAnalytics(ctx context.Context, userID, period string) (PortfolioAnalytics, error) {
	days := 30
	switch period {
	case "", "1m":
	case "3m":
		days = 90
	case "1y":
		days = 365
	default:
		return PortfolioAnalytics{}, storage.Err("VALIDATION", "期間を確認してください", 400)
	}

	var out PortfolioAnalytics
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		local := now.In(portfolioZone)
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, portfolioZone)
		firstDay := today.AddDate(0, 0, 1-days)
		dayKey := today.Format(time.DateOnly)
		out.AsOf = now.UTC()
		out.Allocation = make([]PortfolioAllocation, 0, 3)
		saved, err := s.Store.PortfolioSnapshotsTx(ctx, tx, userID, firstDay.Format(time.DateOnly), dayKey)
		if err != nil {
			return err
		}
		out.History = make([]PortfolioHistoryPoint, 0, len(saved)+1)
		for _, sample := range saved {
			out.History = append(out.History, portfolioHistoryPoint(sample))
			out.LastCompleteDay = sample.Day
		}
		out.Activity, err = s.Store.PortfolioActivityTx(ctx, tx, userID, firstDay, today.AddDate(0, 0, 1))
		if err != nil {
			return err
		}
		sample, allocation, exists, err := s.portfolioValuationTx(ctx, tx, userID, dayKey)
		if err != nil {
			return err
		}
		if exists {
			out.History = append(out.History, portfolioHistoryPoint(sample))
			out.Allocation = allocation
		}
		return nil
	})
	return out, err
}

func portfolioHistoryPoint(sample storage.PortfolioSnapshot) PortfolioHistoryPoint {
	quality := "MARKET"
	if sample.Estimated {
		quality = "ESTIMATE"
	}
	return PortfolioHistoryPoint{
		Date: sample.Day, TotalAssetsJPY: sample.TotalAssetsJPY, FundingJPY: sample.FundingJPY,
		InvestmentPNLJPY: fmtJPY(dec(sample.TotalAssetsJPY).Sub(dec(sample.FundingJPY))), Quality: quality,
	}
}

// Both the historical recorder and the live chart use the account receipt's
// valuation. Reading every account in one transaction prevents transfers from
// appearing as an asset or funding change between the two sides.
func (s *Service) portfolioValuationTx(ctx context.Context, tx *sql.Tx, userID, day string) (storage.PortfolioSnapshot, []PortfolioAllocation, bool, error) {
	accounts, err := s.Store.ListAccountsTx(ctx, tx, userID)
	if err != nil || len(accounts) == 0 {
		return storage.PortfolioSnapshot{}, nil, false, err
	}
	var estimated bool
	total, funding := decimal.Zero, decimal.Zero
	cash, spot, margin := decimal.Zero, decimal.Zero, decimal.Zero
	for _, account := range accounts {
		value, err := s.buildAccountSummaryTx(ctx, tx, account)
		if err != nil {
			return storage.PortfolioSnapshot{}, nil, false, err
		}
		total = total.Add(dec(value.TotalAssetsJPY))
		funding = funding.Add(dec(value.FundingJPY))
		estimated = estimated || value.Valuation.FallbackUsed
		for _, balance := range value.Cash {
			cash = cash.Add(dec(balance.ValueJPY))
		}
		spot = spot.Add(dec(value.HoldingsValueJPY))
		margin = margin.Add(dec(value.MarginEquityJPY))
	}
	sample := storage.PortfolioSnapshot{Day: day, TotalAssetsJPY: fmtJPY(total), FundingJPY: fmtJPY(funding), Estimated: estimated}
	return sample, []PortfolioAllocation{
		{ID: "cash", Label: "現金", ValueJPY: fmtJPY(cash)},
		{ID: "spot", Label: "現物", ValueJPY: fmtJPY(spot)},
		{ID: "margin", Label: "信用", ValueJPY: fmtJPY(margin)},
	}, true, nil
}

// CapturePortfolioSnapshots records only observations made while the server
// is running. Each day's newest observation replaces its earlier sample.
func (s *Service) CapturePortfolioSnapshots(ctx context.Context) error {
	owners, err := s.Store.PortfolioOwners(ctx)
	if err != nil {
		return err
	}
	var result error
	for _, owner := range owners {
		if err := ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
			now := s.now()
			sample, _, exists, err := s.portfolioValuationTx(ctx, tx, owner, now.In(portfolioZone).Format(time.DateOnly))
			if err != nil || !exists {
				return err
			}
			return s.Store.SavePortfolioSnapshotTx(ctx, tx, owner, now, sample)
		})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("portfolio %s: %w", owner, err))
		}
	}
	return result
}
