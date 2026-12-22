package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
)

func (r *marginReplay) loadRows(ctx context.Context) error {
	return forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		var p lineageRow
		if err := rows.Scan(&p.id, &p.account, &p.side, &p.status, &p.qty, &p.deposit, &p.interest, &p.borrow, &p.transferred,
			&p.opened, &p.lotID, &p.parentLotID, &p.transferCount, &p.ccy, &p.ruleVersion, &p.fx); err != nil {
			return err
		}
		r.rows = append(r.rows, p)
		r.lotOf[p.id] = p.lotID
		return nil
	}, `SELECT id,account_id,side,status,quantity,deposit_jpy,accrued_interest_jpy,accrued_borrow_jpy,transferred_value_jpy,
		opened_at,COALESCE(NULLIF(lot_id,''),id),COALESCE(parent_lot_id,''),transfer_count,currency,rule_version,fx_rate_open
		FROM margin_positions WHERE COALESCE(NULLIF(origin_position_id,''),id)=? ORDER BY original_opened_at,id`, r.origin)
}

// openLot starts the replay at the opening fill. It reports false when the
// opening cannot be identified, and the lineage is then left as it is.
func (r *marginReplay) openLot(ctx context.Context) (bool, error) {
	first := r.rows[0]
	qty, price, deposit, account, err := r.s.openingMarginTx(ctx, r.tx, first.id, r.action.InstrumentID, first.side, first.opened.text, first.account)
	if err != nil || !qty.IsPositive() {
		return false, err
	}
	r.entry = price
	basis := marginBasis{deposit: deposit}
	r.accounts[account] = &accountReplay{qty: qty, basis: basis}
	r.lots[r.origin] = &lotReplay{id: r.origin, account: account, qty: qty, basis: basis, opened: parseTime(first.opened),
		fx: dec(first.fx), ruleVersion: first.ruleVersion, ccy: first.ccy}
	return true, nil
}

func (r *marginReplay) loadEvents(ctx context.Context) ([]marginEvent, error) {
	events := []marginEvent{}
	transfers := map[string]bool{}
	for _, load := range []func(context.Context) ([]marginEvent, error){
		r.loadSplits,
		r.loadCloses,
		func(ctx context.Context) ([]marginEvent, error) {
			loaded, err := r.loadTransfers(ctx)
			for _, e := range loaded {
				transfers[e.ref] = true
			}
			return loaded, err
		},
		func(ctx context.Context) ([]marginEvent, error) { return r.loadBoundaries(ctx, transfers) },
		r.loadAccruals,
		r.loadCollateral,
	} {
		loaded, err := load(ctx)
		if err != nil {
			return nil, err
		}
		events = append(events, loaded...)
	}
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if !a.at.Equal(b.at) {
			return a.at.Before(b.at)
		}
		if (a.kind == eventSplit) != (b.kind == eventSplit) {
			return a.kind == eventSplit
		}
		if a.seq > 0 && b.seq > 0 && a.seq != b.seq {
			return a.seq < b.seq
		}
		return marginEventOrder[a.kind] < marginEventOrder[b.kind]
	})
	return events, nil
}

func (r *marginReplay) loadSplits(ctx context.Context) ([]marginEvent, error) {
	splits, err := r.s.splitsTx(ctx, r.tx, r.action.InstrumentID)
	if err != nil {
		return nil, err
	}
	opened, now := parseTime(r.rows[0].opened), r.s.now()
	out := []marginEvent{}
	for _, sp := range splits {
		if sp.at.After(opened) && !sp.at.After(now) {
			out = append(out, marginEvent{kind: eventSplit, at: sp.at, ratio: sp.ratio})
		}
	}
	return out, nil
}

// rowIDs returns the placeholders and arguments that select the lineage's rows.
func (r *marginReplay) rowIDs() (string, []any) {
	args := make([]any, len(r.rows))
	for i, p := range r.rows {
		args[i] = p.id
	}
	return placeholders(len(args)), args
}

func (r *marginReplay) loadCloses(ctx context.Context) ([]marginEvent, error) {
	in, ids := r.rowIDs()
	out := []marginEvent{}
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		e := marginEvent{kind: eventClose}
		var qty, price, fx, fee, cash decColumn
		var at timeColumn
		var position string
		if err := rows.Scan(&e.account, &qty, &price, &fx, &fee, &cash, &at, &e.seq, &position); err != nil {
			return err
		}
		e.at, e.lotID = parseTime(at), r.lotOf[position]
		e.qty, e.price, e.fx, e.fee, e.cash = dec(qty), dec(price), dec(fx), dec(fee), dec(cash)
		out = append(out, e)
		return nil
	}, `SELECT f.account_id,f.quantity,f.price,f.fx_rate,f.fee_jpy,f.settled_amount_jpy,f.filled_at,f.operation_seq,f.margin_position_id
		FROM fills f LEFT JOIN orders o ON o.id=f.order_id
		WHERE f.product='MARGIN' AND f.effect='CLOSE' AND (f.margin_position_id IN (`+in+`) OR o.margin_position_id IN (`+in+`))
		ORDER BY f.filled_at,f.id`, append(slices.Clone(ids), ids...)...)
	return out, err
}

func (r *marginReplay) loadTransfers(ctx context.Context) ([]marginEvent, error) {
	in, ids := r.rowIDs()
	out := []marginEvent{}
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		e := marginEvent{kind: eventTransfer}
		var detail, source, created string
		var qty decColumn
		var at timeColumn
		if err := rows.Scan(&e.ref, &e.account, &e.other, &qty, &detail, &at, &e.seq, &source, &created); err != nil {
			return err
		}
		var meta struct {
			ValueJPY decColumn `json:"valueJpy"`
			Price    decColumn `json:"price"`
			FXRate   decColumn `json:"fxRate"`
		}
		if err := json.Unmarshal([]byte(detail), &meta); err != nil {
			return fmt.Errorf("transfer detail: %w", err)
		}
		e.at, e.qty, e.price, e.fx = parseTime(at), dec(qty), dec(meta.Price), dec(meta.FXRate)
		e.lotID, e.newLotID = r.lotOf[source], r.lotOf[created]
		e.recordedValue, e.hasRecordedValue = dec(meta.ValueJPY), meta.ValueJPY.text != ""
		out = append(out, e)
		return nil
	}, `SELECT t.id,t.from_account_id,t.to_account_id,ti.quantity,ti.detail_json,t.created_at,t.operation_seq,ti.margin_position_id,
		COALESCE(json_extract(ti.detail_json,'$.newPositionId'),'')
		FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id WHERE ti.kind='MARGIN' AND t.status='COMPLETED'
		AND (ti.margin_position_id IN (`+in+`) OR json_extract(ti.detail_json,'$.newPositionId') IN (`+in+`))`, append(slices.Clone(ids), ids...)...)
	return out, err
}

// loadBoundaries reads the money flows (deposits, other transfers) at which the
// value of this lineage was recorded. Its own transfers are replayed instead.
func (r *marginReplay) loadBoundaries(ctx context.Context, own map[string]bool) ([]marginEvent, error) {
	out := []marginEvent{}
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		e := marginEvent{kind: eventBoundary}
		var kind, ref string
		var at timeColumn
		var price, fx decColumn
		if err := rows.Scan(&e.eventID, &e.account, &kind, &ref, &at, &e.seq, &price, &fx); err != nil {
			return err
		}
		if kind == "TRANSFER" && own[ref] {
			return nil
		}
		e.at, e.price, e.fx = parseTime(at), dec(price), dec(fx)
		out = append(out, e)
		return nil
	}, `SELECT e.id,e.account_id,e.kind,e.ref_id,e.occurred_at,e.operation_seq,f.price,f.fx_rate
		FROM performance_flow_margin_facts f JOIN performance_flow_events e ON e.id=f.event_id AND e.account_id=f.account_id
		WHERE f.origin_position_id=?1 AND e.account_id IN (
			SELECT account_id FROM margin_origin_accounts WHERE origin_position_id=?1
			UNION SELECT account_id FROM margin_positions WHERE COALESCE(NULLIF(origin_position_id,''),id)=?1)
		ORDER BY e.occurred_at,e.rowid`, r.origin)
	return out, err
}

func (r *marginReplay) loadAccruals(ctx context.Context) ([]marginEvent, error) {
	in, ids := r.rowIDs()
	out := []marginEvent{}
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		e := marginEvent{kind: eventAccrual}
		var interest, borrow decColumn
		var at timeColumn
		var position string
		if err := rows.Scan(&e.eventID, &e.account, &interest, &borrow, &at, &e.seq, &position); err != nil {
			return err
		}
		e.at, e.lotID, e.interest, e.borrow = parseTime(at), r.lotOf[position], dec(interest), dec(borrow)
		out = append(out, e)
		return nil
	}, `SELECT id,account_id,interest_jpy,borrow_jpy,accrued_at,operation_seq,position_id FROM margin_accrual_events WHERE position_id IN (`+in+`)`, ids...)
	return out, err
}

func (r *marginReplay) loadCollateral(ctx context.Context) ([]marginEvent, error) {
	in, ids := r.rowIDs()
	out := []marginEvent{}
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		e := marginEvent{kind: eventCollateral}
		var amount decColumn
		var at timeColumn
		var position string
		if err := rows.Scan(&e.account, &amount, &at, &e.seq, &position); err != nil {
			return err
		}
		e.at, e.lotID, e.amount = parseTime(at), r.lotOf[position], dec(amount)
		out = append(out, e)
		return nil
	}, `SELECT account_id,amount_jpy,event_at,operation_seq,position_id FROM margin_collateral_events WHERE position_id IN (`+in+`)`, ids...)
	return out, err
}
