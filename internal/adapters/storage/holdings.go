package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Holding struct {
	ID                   string          `json:"id"`
	AccountID            string          `json:"accountId"`
	InstrumentID         string          `json:"instrumentId"`
	Symbol               string          `json:"symbol"`
	Name                 string          `json:"name"`
	Market               rules.Market    `json:"market"`
	Currency             money.Currency  `json:"currency"`
	Quantity             decimal.Decimal `json:"-"`
	QuantityS            string          `json:"quantity"`
	AvgCost              decimal.Decimal `json:"-"`
	AvgCostS             string          `json:"avgCost"`
	CostBasisNative      decimal.Decimal `json:"-"`
	CostBasisNativeS     string          `json:"costBasisNative"`
	TransferredValueJPY  decimal.Decimal `json:"-"`
	TransferredValueJPYS string          `json:"transferredValueJpy"`
	TransferredQuantity  decimal.Decimal `json:"-"`
	TransferredQuantityS string          `json:"transferredQuantity"`
	TransferCount        int             `json:"transferCount"`
	OpenedAt             time.Time       `json:"openedAt"`
	UpdatedAt            time.Time       `json:"updatedAt"`
}

type MarginPosition struct {
	ID                   string          `json:"id"`
	AccountID            string          `json:"accountId"`
	InstrumentID         string          `json:"instrumentId"`
	Symbol               string          `json:"symbol"`
	Name                 string          `json:"name"`
	Market               rules.Market    `json:"market"`
	Currency             money.Currency  `json:"currency"`
	Side                 string          `json:"side"`
	Quantity             decimal.Decimal `json:"-"`
	QuantityS            string          `json:"quantity"`
	EntryPrice           decimal.Decimal `json:"-"`
	EntryPriceS          string          `json:"entryPrice"`
	FXRateOpen           decimal.Decimal `json:"-"`
	FXRateOpenS          string          `json:"fxRateOpen"`
	DepositJPY           decimal.Decimal `json:"-"`
	DepositJPYS          string          `json:"depositJpy"`
	AccruedInterestJPY   decimal.Decimal `json:"-"`
	AccruedInterestJPYS  string          `json:"accruedInterestJpy"`
	AccruedBorrowJPY     decimal.Decimal `json:"-"`
	AccruedBorrowJPYS    string          `json:"accruedBorrowJpy"`
	RealizedPNLJPY       decimal.Decimal `json:"-"`
	RealizedPNLJPYS      string          `json:"realizedPnlJpy"`
	TransferredValueJPY  decimal.Decimal `json:"-"`
	TransferredValueJPYS string          `json:"transferredValueJpy"`
	TransferCount        int             `json:"transferCount"`
	Status               string          `json:"status"`
	OpenedAt             time.Time       `json:"openedAt"`
	OriginalOpenedAt     time.Time       `json:"originalOpenedAt"`
	ClosedAt             *time.Time      `json:"closedAt,omitempty"`
	ClosePrice           decimal.Decimal `json:"-"`
	ClosePriceS          string          `json:"closePrice,omitempty"`
	CloseFX              decimal.Decimal `json:"-"`
	CloseReason          string          `json:"closeReason,omitempty"`
	RuleProfile          string          `json:"ruleProfile"`
	RuleVersion          string          `json:"ruleVersion"`
}

func (s *Store) Holdings(ctx context.Context, accountID string) ([]Holding, error) {
	return s.holdings(ctx, s.DB, accountID)
}

func (s *Store) HoldingsTx(ctx context.Context, tx *sql.Tx, accountID string) ([]Holding, error) {
	return s.holdings(ctx, tx, accountID)
}

func (s *Store) holdings(ctx context.Context, q querier, accountID string) ([]Holding, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,
		transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at FROM holdings WHERE account_id=? AND quantity<>'0' ORDER BY symbol`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Holding{}
	for rows.Next() {
		var h Holding
		var qty, avg, basis, tv, tq decColumn
		var opened, updated timeColumn
		if err := rows.Scan(&h.ID, &h.AccountID, &h.InstrumentID, &h.Symbol, &h.Name, &h.Market, &h.Currency, &qty, &avg, &basis, &tv, &tq, &h.TransferCount, &opened, &updated); err != nil {
			return nil, err
		}
		h.Quantity, h.AvgCost, h.CostBasisNative, h.TransferredValueJPY = dec(qty), dec(avg), dec(basis), dec(tv)
		h.QuantityS, h.AvgCostS, h.CostBasisNativeS, h.TransferredValueJPYS = qty.text, avg.text, basis.text, tv.text
		h.TransferredQuantity, h.TransferredQuantityS = dec(tq), tq.text
		h.OpenedAt, h.UpdatedAt = parseTime(opened), parseTime(updated)
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) MarginPositions(ctx context.Context, accountID string, includeClosed bool) ([]MarginPosition, error) {
	return s.marginPositions(ctx, s.DB, accountID, includeClosed)
}

// MarginPositionsTx lists the open positions of an account.
func (s *Store) MarginPositionsTx(ctx context.Context, tx *sql.Tx, accountID string) ([]MarginPosition, error) {
	return s.marginPositions(ctx, tx, accountID, false)
}

func (s *Store) marginPositions(ctx context.Context, q querier, accountID string, includeClosed bool) ([]MarginPosition, error) {
	query := `SELECT ` + marginPositionCols + ` FROM margin_positions WHERE account_id=?`
	if !includeClosed {
		query += ` AND status='OPEN'`
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY original_opened_at,id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MarginPosition{}
	for rows.Next() {
		p, err := scanMarginPosition(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const marginPositionCols = `id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
	accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,opened_at,original_opened_at,
	closed_at,close_price,close_fx,close_reason,rule_profile,rule_version`

func scanMarginPosition(row interface{ Scan(...any) error }) (MarginPosition, error) {
	var p MarginPosition
	var qty, entry, fx, dep, ai, ab, rp, tv decColumn
	var opened, original timeColumn
	var closed timeColumn
	var closePrice, closeFX decColumn
	if err := row.Scan(&p.ID, &p.AccountID, &p.InstrumentID, &p.Symbol, &p.Name, &p.Market, &p.Currency, &p.Side, &qty, &entry, &fx, &dep,
		&ai, &ab, &rp, &tv, &p.TransferCount, &p.Status, &opened, &original, &closed, &closePrice, &closeFX, &p.CloseReason, &p.RuleProfile, &p.RuleVersion); err != nil {
		return MarginPosition{}, err
	}
	p.Quantity, p.EntryPrice, p.FXRateOpen, p.DepositJPY = dec(qty), dec(entry), dec(fx), dec(dep)
	p.AccruedInterestJPY, p.AccruedBorrowJPY, p.RealizedPNLJPY, p.TransferredValueJPY = dec(ai), dec(ab), dec(rp), dec(tv)
	p.QuantityS, p.EntryPriceS, p.FXRateOpenS, p.DepositJPYS = qty.text, entry.text, fx.text, dep.text
	p.AccruedInterestJPYS, p.AccruedBorrowJPYS, p.RealizedPNLJPYS, p.TransferredValueJPYS = ai.text, ab.text, rp.text, tv.text
	p.OpenedAt, p.OriginalOpenedAt = parseTime(opened), parseTime(original)
	p.ClosePrice, p.ClosePriceS, p.CloseFX = dec(closePrice), closePrice.text, dec(closeFX)
	p.ClosedAt = closed.ptr()
	return p, nil
}
