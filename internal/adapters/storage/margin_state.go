package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type MarginState struct {
	AccountID          string          `json:"accountId"`
	CallStatus         string          `json:"callStatus"`
	CallDeadline       *time.Time      `json:"callDeadline,omitempty"`
	CallReason         string          `json:"callReason"`
	CallMarket         string          `json:"callMarket"`
	NegativeEquityJPY  decimal.Decimal `json:"-"`
	NegativeEquityJPYS string          `json:"negativeEquityJpy"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

// AddMarginCall sets a call deadline only on first breach, preserving an
// existing deadline and its liability history.
func (s *Store) AddMarginCall(ctx context.Context, accountID, reason, market string, deadline time.Time) error {
	now := fmtTime(s.now())
	_, err := s.DB.ExecContext(ctx, `UPDATE margin_states SET call_status='CALL',call_deadline=?,call_reason=?,call_market=?,updated_at=?
		WHERE account_id=? AND (call_status<>'CALL' OR call_deadline IS NULL)`, fmtTime(deadline), reason, market, now, accountID)
	return err
}

// MarkForcedPending records that a forced liquidation already executed at
// least one eligible position but still has positions deferred (for example a
// market that is closed). The account-level call remains in force until all
// positions are gone; a later maintenance run must resume the forced close.
func (s *Store) MarkForcedPendingTx(ctx context.Context, tx *sql.Tx, accountID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE margin_states SET call_status='CALL',call_reason='FORCED_PENDING',updated_at=? WHERE account_id=?`, fmtTime(s.now()), accountID)
	return err
}

func (s *Store) ClearMarginCall(ctx context.Context, accountID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE margin_states SET call_status='NONE',call_deadline=NULL,call_reason='',call_market='',updated_at=? WHERE account_id=?`,
		s.nowString(), accountID)
	return err
}

func (s *Store) SetNegativeEquity(ctx context.Context, accountID string, amount decimal.Decimal) error {
	return s.setNegativeEquity(ctx, s.DB, accountID, amount)
}

func (s *Store) SetNegativeEquityTx(ctx context.Context, tx *sql.Tx, accountID string, amount decimal.Decimal) error {
	return s.setNegativeEquity(ctx, tx, accountID, amount)
}

func (s *Store) setNegativeEquity(ctx context.Context, q querier, accountID string, amount decimal.Decimal) error {
	_, err := q.ExecContext(ctx, `UPDATE margin_states SET negative_equity_jpy=?,updated_at=? WHERE account_id=?`,
		decs(amount.Round(0)), fmtTime(s.now()), accountID)
	return err
}

func (s *Store) MarginState(ctx context.Context, accountID string) (MarginState, error) {
	return s.marginState(ctx, s.DB, accountID)
}

func (s *Store) MarginStateTx(ctx context.Context, tx *sql.Tx, accountID string) (MarginState, error) {
	return s.marginState(ctx, tx, accountID)
}

func (s *Store) marginState(ctx context.Context, q querier, accountID string) (MarginState, error) {
	var m MarginState
	var deadline timeColumn
	var neg decColumn
	var updated timeColumn
	err := q.QueryRowContext(ctx, `SELECT account_id,call_status,call_deadline,call_reason,call_market,negative_equity_jpy,updated_at
		FROM margin_states WHERE account_id=?`, accountID).Scan(&m.AccountID, &m.CallStatus, &deadline, &m.CallReason, &m.CallMarket, &neg, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return MarginState{AccountID: accountID, CallStatus: "NONE", NegativeEquityJPY: decimal.Zero, NegativeEquityJPYS: "0", UpdatedAt: s.now()}, nil
	}
	if err != nil {
		return MarginState{}, err
	}
	m.CallDeadline = deadline.ptr()
	m.NegativeEquityJPY, m.NegativeEquityJPYS, m.UpdatedAt = dec(neg), neg.text, parseTime(updated)
	return m, nil
}
