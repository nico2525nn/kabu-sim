package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type Performance struct {
	AccountID          string          `json:"accountId"`
	CumulativeFactor   decimal.Decimal `json:"-"`
	CumulativeFactorS  string          `json:"cumulativeFactor"`
	BaseEquityJPY      decimal.Decimal `json:"-"`
	BaseEquityJPYS     string          `json:"baseEquityJpy"`
	InitialDepositJPY  decimal.Decimal `json:"-"`
	InitialDepositJPYS string          `json:"initialDepositJpy"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

type marginFlowFact struct {
	Before, After, Price, FX, CashBaked decimal.Decimal
}

type spotFlowFact struct {
	BeforeQty, AfterQty, Price, FX, SplitFactor decimal.Decimal
	MovementSeq                                 int64
}

func (s *Store) rememberMarginOwnerTx(ctx context.Context, tx *sql.Tx, origin, accountID string) error {
	if origin == "" || accountID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		VALUES(?,?,?)`, origin, accountID, fmtTime(s.now()))
	return err
}

// marginFlowFactsTx snapshots the recorded margin equity of every origin that
// has ever appeared in the account, including origins already closed before
// the flow. A closed origin contributes zero margin equity but may carry an
// applied cash restatement; that cash basis is stored separately so later
// corporate actions can correct the flow boundary without double-applying.
func (s *Store) marginFlowFactsTx(ctx context.Context, tx *sql.Tx, accountID string) (map[string]marginFlowFact, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(NULLIF(p.origin_position_id,''),p.id),p.currency,p.side,p.status,p.quantity,
		p.entry_price,p.deposit_jpy,p.accrued_interest_jpy,p.accrued_borrow_jpy,COALESCE(q.price,'')
		FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
		WHERE p.account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	out := map[string]marginFlowFact{}
	for rows.Next() {
		var origin, ccy, side, status string
		var qty, entry, dep, ai, ab, price decColumn
		if err := rows.Scan(&origin, &ccy, &side, &status, &qty, &entry, &dep, &ai, &ab, &price); err != nil {
			rows.Close()
			return nil, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		if err := s.rememberMarginOwnerTx(ctx, tx, origin, accountID); err != nil {
			rows.Close()
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			// No value can be stated, so none is recorded as a fact.
			continue
		}
		f := out[origin]
		if status == "OPEN" && dec(qty).IsPositive() {
			d := dec(qty).Mul(p.Sub(dec(entry)))
			if side == "SHORT" {
				d = dec(qty).Mul(dec(entry).Sub(p))
			}
			rate := decimal.NewFromInt(1)
			if ccy == string(money.USD) {
				rate = fx
				d = d.Mul(fx)
			}
			equity := dec(dep).Sub(dec(ai)).Sub(dec(ab)).Add(d)
			f.Before = f.Before.Add(equity)
			f.After = f.After.Add(equity)
			f.Price, f.FX = p, rate
		} else if !f.Price.IsPositive() {
			f.Price = p
			if ccy == string(money.USD) {
				f.FX = fx
			} else {
				f.FX = decimal.NewFromInt(1)
			}
		}
		out[origin] = f
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	restRows, err := tx.QueryContext(ctx, `SELECT origin_position_id,cash_delta_jpy FROM corporate_action_account_restatements WHERE account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	for restRows.Next() {
		var origin string
		var delta decColumn
		if err := restRows.Scan(&origin, &delta); err != nil {
			restRows.Close()
			return nil, err
		}
		f := out[origin]
		f.CashBaked = f.CashBaked.Add(dec(delta))
		out[origin] = f
	}
	if err := closeRows(restRows); err != nil {
		return nil, err
	}
	ownerRows, err := tx.QueryContext(ctx, `SELECT origin_position_id FROM margin_origin_accounts WHERE account_id=?
		UNION SELECT origin_position_id FROM performance_flow_margin_facts WHERE account_id=?`, accountID, accountID)
	if err != nil {
		return nil, err
	}
	owners := []string{}
	for ownerRows.Next() {
		var origin string
		if err := ownerRows.Scan(&origin); err != nil {
			ownerRows.Close()
			return nil, err
		}
		owners = append(owners, origin)
	}
	if err := closeRows(ownerRows); err != nil {
		return nil, err
	}
	for _, origin := range owners {
		if _, exists := out[origin]; exists {
			continue
		}
		var ccy, side string
		var price, entry decColumn
		err := tx.QueryRowContext(ctx, `SELECT p.currency,p.side,p.entry_price,COALESCE(q.price,'')
			FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
			WHERE COALESCE(NULLIF(p.origin_position_id,''),p.id)=?
			ORDER BY p.original_opened_at DESC,p.id LIMIT 1`, origin).Scan(&ccy, &side, &entry, &price)
		if err == sql.ErrNoRows {
			var fx decColumn
			if err := tx.QueryRowContext(ctx, `SELECT price,fx_rate FROM performance_flow_margin_facts
				WHERE origin_position_id=? AND account_id=? ORDER BY rowid DESC LIMIT 1`, origin, accountID).Scan(&price, &fx); err == nil {
				out[origin] = marginFlowFact{Price: dec(price), FX: dec(fx)}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			continue
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		rate := decimal.NewFromInt(1)
		if ccy == string(money.USD) {
			rate = fx
		}
		f := out[origin]
		f.Price, f.FX = p, rate
		out[origin] = f
	}
	return out, nil
}

// spotFlowFactsTx records the quantity and valuation basis of every spot
// holding at a flow boundary. split_factor is the already-applied split factor
// at recording time; later replay multiplies only the quantity that existed at
// the boundary, never a post-event sale/transfer unit.
func (s *Store) spotFlowFactsTx(ctx context.Context, tx *sql.Tx, accountID string) (map[string]spotFlowFact, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.currency,COALESCE(h.quantity,'0'),COALESCE(h.avg_cost,'0'),COALESCE(q.price,''),
		COALESCE((SELECT m.avg_cost_after FROM holding_movements m WHERE m.account_id=? AND m.instrument_id=i.id ORDER BY m.rowid DESC LIMIT 1),'0'),
		COALESCE((SELECT MAX(m.rowid) FROM holding_movements m WHERE m.account_id=? AND m.instrument_id=i.id),0)
		FROM instruments i
		LEFT JOIN holdings h ON h.account_id=? AND h.instrument_id=i.id
		LEFT JOIN quotes q ON q.instrument_id=i.id
		WHERE i.id IN (SELECT instrument_id FROM holding_movements WHERE account_id=?
			UNION SELECT instrument_id FROM holdings WHERE account_id=?)
		ORDER BY i.id`, accountID, accountID, accountID, accountID, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]spotFlowFact{}
	for rows.Next() {
		var instrument, ccy string
		var price, avg, lastAvg, qty decColumn
		var seq int64
		if err := rows.Scan(&instrument, &ccy, &qty, &avg, &price, &lastAvg, &seq); err != nil {
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			continue
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(avg)
		}
		if !p.IsPositive() {
			p = dec(lastAvg)
		}
		rate := decimal.NewFromInt(1)
		if ccy == string(money.USD) {
			rate = fx
		}
		factor, err := s.spotSplitFactorTx(ctx, tx, instrument, s.now(), true)
		if err != nil {
			return nil, err
		}
		q := dec(qty)
		out[instrument] = spotFlowFact{BeforeQty: q, AfterQty: q, Price: p, FX: rate, SplitFactor: factor, MovementSeq: seq}
	}
	return out, rows.Err()
}

func (s *Store) applyFlowTxRef(ctx context.Context, tx *sql.Tx, accountID string, before AccountEquity, flow decimal.Decimal, after AccountEquity, kind, refID string) error {
	marginFacts, err := s.marginFlowFactsTx(ctx, tx, accountID)
	if err != nil {
		return err
	}
	spotFacts, err := s.spotFlowFactsTx(ctx, tx, accountID)
	if err != nil {
		return err
	}
	return s.applyFlowTxRefFacts(ctx, tx, accountID, before, flow, after, kind, refID, marginFacts, spotFacts)
}

func (s *Store) applyFlowTxRefFacts(ctx context.Context, tx *sql.Tx, accountID string, before AccountEquity, flow decimal.Decimal, after AccountEquity,
	kind, refID string, facts map[string]marginFlowFact, spotFacts map[string]spotFlowFact) error {
	var factor, base decColumn
	err := tx.QueryRowContext(ctx, `SELECT cumulative_factor,base_equity_jpy FROM account_performance WHERE account_id=?`, accountID).Scan(&factor, &base)
	if err != nil {
		return err
	}
	beforeJPY, afterJPY := before.JPY, after.JPY
	if !before.Known || !after.Known {
		// The dollars in this account cannot be valued now. The boundary keeps the
		// last known value plus the flow, so the return neither gains nor loses
		// here and the change since then is counted at the next boundary.
		beforeJPY = dec(base)
		afterJPY = beforeJPY.Add(flow)
	}
	newFactor, newBase := portfolioApply(dec(factor), dec(base), beforeJPY, afterJPY)
	_, err = tx.ExecContext(ctx, `UPDATE account_performance SET cumulative_factor=?,base_equity_jpy=?,updated_at=? WHERE account_id=?`,
		decs(newFactor), decs(newBase), fmtTime(s.now()), accountID)
	if err != nil {
		return err
	}
	baked := decimal.Zero
	arows, err := tx.QueryContext(ctx, `SELECT after_delta_jpy FROM performance_flow_adjustments WHERE account_id=?`, accountID)
	if err != nil {
		return err
	}
	for arows.Next() {
		var v decColumn
		if err := arows.Scan(&v); err != nil {
			arows.Close()
			return err
		}
		baked = baked.Add(dec(v))
	}
	if err := closeRows(arows); err != nil {
		return err
	}
	eventID := NewID("pfe")
	eventSeq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO performance_flow_events(id,account_id,kind,ref_id,before_jpy,flow_jpy,after_jpy,applied_adjustment_jpy,operation_seq,occurred_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		eventID, accountID, kind, refID, beforeJPY.String(), flow.String(), afterJPY.String(), baked.String(), eventSeq, fmtTime(s.now())); err != nil {
		return err
	}
	for origin, f := range facts {
		if f.Price.IsZero() && f.CashBaked.IsZero() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO performance_flow_margin_facts(event_id,account_id,origin_position_id,before_jpy,after_jpy,price,fx_rate,cash_baked_jpy)
			VALUES(?,?,?,?,?,?,?,?)`, eventID, accountID, origin, f.Before.String(), f.After.String(), f.Price.String(), f.FX.String(), f.CashBaked.String()); err != nil {
			return err
		}
	}
	for instrument, f := range spotFacts {
		if f.Price.IsZero() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO performance_flow_spot_facts(event_id,account_id,instrument_id,before_qty,after_qty,price,fx_rate,split_factor,movement_seq)
			VALUES(?,?,?,?,?,?,?,?,?)`, eventID, accountID, instrument, f.BeforeQty.String(), f.AfterQty.String(),
			f.Price.String(), f.FX.String(), f.SplitFactor.String(), f.MovementSeq); err != nil {
			return err
		}
	}
	return nil
}

// rebuildPerformanceTx replays recorded cash-flow boundaries with all current
// canonical flow adjustments. Trades/prices between boundaries are reflected
// in the recorded before/after values; they are never reset.
func (s *Store) rebuildPerformanceTx(ctx context.Context, tx *sql.Tx, accountID string) error {
	initial := decimal.Zero
	var initialStr decColumn
	if err := tx.QueryRowContext(ctx, `SELECT initial_deposit_jpy FROM account_performance WHERE account_id=?`, accountID).Scan(&initialStr); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	initial = dec(initialStr)
	factor, base := decimal.NewFromInt(1), initial
	var eventCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_flow_events WHERE account_id=?`, accountID).Scan(&eventCount); err != nil {
		return err
	}
	if eventCount == 0 {
		// Never reset a legacy chain that predates recorded flow facts.
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,before_jpy,flow_jpy,after_jpy FROM performance_flow_events WHERE account_id=? ORDER BY occurred_at,rowid`, accountID)
	if err != nil {
		return err
	}
	type ev struct {
		id                  string
		before, flow, after decColumn
	}
	evs := []ev{}
	for rows.Next() {
		var e ev
		if err := rows.Scan(&e.id, &e.before, &e.flow, &e.after); err != nil {
			rows.Close()
			return err
		}
		evs = append(evs, e)
	}
	if err := closeRows(rows); err != nil {
		return err
	}
	for _, e := range evs {
		beforeDelta, afterDelta := decimal.Zero, decimal.Zero
		arows, err := tx.QueryContext(ctx, `SELECT before_delta_jpy,after_delta_jpy FROM performance_flow_adjustments WHERE event_id=? AND account_id=?`, e.id, accountID)
		if err != nil {
			return err
		}
		for arows.Next() {
			var bv, av decColumn
			if err := arows.Scan(&bv, &av); err != nil {
				arows.Close()
				return err
			}
			beforeDelta = beforeDelta.Add(dec(bv))
			afterDelta = afterDelta.Add(dec(av))
		}
		if err := closeRows(arows); err != nil {
			return err
		}
		before := dec(e.before).Add(beforeDelta)
		after := dec(e.after).Add(afterDelta)
		if base.IsPositive() && before.IsPositive() {
			factor = factor.Mul(before.Div(base))
		}
		if after.IsPositive() {
			base = after
		} else {
			base = decimal.Zero
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_performance SET cumulative_factor=?,base_equity_jpy=?,updated_at=? WHERE account_id=?`,
		factor.String(), base.String(), fmtTime(s.now()), accountID)
	return err
}

func portfolioApply(factor, base, before, after decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	if base.IsPositive() && before.IsPositive() {
		factor = factor.Mul(before.Div(base))
	}
	if after.IsPositive() {
		return factor, after
	}
	return factor, decimal.Zero
}

func (s *Store) PerformanceTx(ctx context.Context, tx *sql.Tx, accountID string) (Performance, error) {
	return s.performance(ctx, tx, accountID)
}

func (s *Store) performance(ctx context.Context, q querier, accountID string) (Performance, error) {
	var p Performance
	var factor, base, initial decColumn
	var updated timeColumn
	err := q.QueryRowContext(ctx, `SELECT account_id,cumulative_factor,base_equity_jpy,initial_deposit_jpy,updated_at
		FROM account_performance WHERE account_id=?`, accountID).Scan(&p.AccountID, &factor, &base, &initial, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Performance{}, ErrNotFound
	}
	if err != nil {
		return Performance{}, err
	}
	p.CumulativeFactor, p.BaseEquityJPY, p.InitialDepositJPY = dec(factor), dec(base), dec(initial)
	p.CumulativeFactorS, p.BaseEquityJPYS, p.InitialDepositJPYS = factor.text, base.text, initial.text
	p.UpdatedAt = parseTime(updated)
	return p, nil
}
