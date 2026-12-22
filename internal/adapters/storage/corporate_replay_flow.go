package storage

import (
	"context"
	"database/sql"

	"github.com/shopspring/decimal"
)

func (s *Store) transferFlowEventIDTx(ctx context.Context, tx *sql.Tx, accountID, transferID string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM performance_flow_events WHERE account_id=? AND ref_id=? AND kind='TRANSFER'
		ORDER BY occurred_at,rowid LIMIT 1`, accountID, transferID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

func (s *Store) recordFlowAdjustmentTx(ctx context.Context, tx *sql.Tx, actionID, origin, eventID, accountID string,
	targetBefore, targetAfter decimal.Decimal) (bool, error) {
	priorBefore, priorAfter := decimal.Zero, decimal.Zero
	rows, err := tx.QueryContext(ctx, `SELECT before_delta_jpy,after_delta_jpy FROM performance_flow_adjustments
		WHERE origin_position_id=? AND event_id=? AND account_id=?`, origin, eventID, accountID)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var bv, av decColumn
		if err := rows.Scan(&bv, &av); err != nil {
			rows.Close()
			return false, err
		}
		priorBefore = priorBefore.Add(dec(bv))
		priorAfter = priorAfter.Add(dec(av))
	}
	if err := closeRows(rows); err != nil {
		return false, err
	}
	incBefore := targetBefore.Sub(priorBefore)
	incAfter := targetAfter.Sub(priorAfter)
	if incBefore.IsZero() && incAfter.IsZero() {
		return false, nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO performance_flow_adjustments(action_id,origin_position_id,event_id,account_id,before_delta_jpy,after_delta_jpy,applied_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_id,origin_position_id,event_id,account_id) DO UPDATE SET
		before_delta_jpy=excluded.before_delta_jpy, after_delta_jpy=excluded.after_delta_jpy, applied_at=excluded.applied_at`,
		actionID, origin, eventID, accountID, incBefore.String(), incAfter.String(), fmtTime(s.now()))
	return err == nil, err
}

// recordFlowBoundaryTx combines three correction sources for one historical
// flow boundary: remaining/closed margin equity, realized close cash
// (correctBy-recordedBy), and the cash restatement already baked into the
// immutable flow fact. A fact is required; missing legacy facts are not guessed.
func (s *Store) recordFlowBoundaryTx(ctx context.Context, tx *sql.Tx, actionID, origin, eventID, accountID string,
	canonicalBefore, canonicalAfter, cashTotal decimal.Decimal, marginValid bool) (bool, error) {
	var factBefore, factAfter, cashBaked decColumn
	err := tx.QueryRowContext(ctx, `SELECT before_jpy,after_jpy,cash_baked_jpy FROM performance_flow_margin_facts
		WHERE event_id=? AND account_id=? AND origin_position_id=?`, eventID, accountID, origin).
		Scan(&factBefore, &factAfter, &cashBaked)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	marginBefore, marginAfter := decimal.Zero, decimal.Zero
	if marginValid {
		marginBefore = canonicalBefore.Sub(dec(factBefore))
		marginAfter = canonicalAfter.Sub(dec(factAfter))
	}
	cashDelta := cashTotal.Sub(dec(cashBaked))
	targetBefore := marginBefore.Add(cashDelta)
	targetAfter := marginAfter.Add(cashDelta)
	return s.recordFlowAdjustmentTx(ctx, tx, actionID, origin, eventID, accountID, targetBefore, targetAfter)
}
