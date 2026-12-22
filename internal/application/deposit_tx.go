package application

import (
	"context"
	"database/sql"
	"encoding/json"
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
		fx, err := s.Store.FXRateTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		depositJPY = amount.Amount.Mul(fx)
	}
	if err := s.topUpFromDepositTx(ctx, tx, acc, depositJPY.Round(0)); err != nil {
		return nil, err
	}
	eq, err := s.Store.EquityTx(ctx, tx, acc.ID)
	if err != nil {
		return nil, err
	}
	if eq.Known && !eq.JPY.IsNegative() {
		if err := s.Store.SetNegativeEquityTx(ctx, tx, acc.ID, decimal.Zero); err != nil {
			return nil, err
		}
	}
	sum, err := s.accountSummaryTx(ctx, tx, acc)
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
	// A deposit is accepted before the first FX rate arrives; USD positions
	// cannot be valued then and are left to the maintenance check. Any other
	// failure aborts the deposit.
	fx, fxErr := s.Store.FXRateTx(ctx, tx)
	if fxErr != nil && !storage.FXUnavailable(fxErr) {
		return fxErr
	}
	budget := depositJPY
	for _, mk := range []rules.Market{rules.JP, rules.US} {
		var legs []portfolio.MarginLeg
		for _, p := range positions {
			if p.Market != mk || (p.Currency == money.USD && fxErr != nil) {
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
				if profile, err = s.marginProfile(s.ruleForTx(ctx, tx, p.RuleVersion)); err != nil {
					return err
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
