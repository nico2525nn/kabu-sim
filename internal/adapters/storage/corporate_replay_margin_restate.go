package storage

import (
	"context"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

func (r *marginReplay) recordFlowValues(ctx context.Context) error {
	record := func(eventID, account string, v flowValue, priced bool) error {
		changed, err := r.s.recordFlowBoundaryTx(ctx, r.tx, r.action.ID, r.origin, eventID, account, v.before, v.after, v.cash, priced)
		if changed {
			r.affected[account] = true
		}
		return err
	}
	for _, ref := range sortedKeys(r.transferValues) {
		for _, account := range sortedKeys(r.transferValues[ref]) {
			eventID, err := r.s.transferFlowEventIDTx(ctx, r.tx, account, ref)
			if err != nil {
				return err
			}
			if eventID == "" {
				continue
			}
			if err := record(eventID, account, *r.transferValues[ref][account], true); err != nil {
				return err
			}
		}
	}
	for _, b := range r.boundaries {
		if err := record(b.eventID, b.account, b.flowValue, b.priced); err != nil {
			return err
		}
	}
	return nil
}

// projectLots writes each lot to its own rows. Different lots never merge.
func (r *marginReplay) projectLots(ctx context.Context) error {
	rowsOf := map[string][]lineageRow{}
	for _, p := range r.rows {
		rowsOf[p.lotID] = append(rowsOf[p.lotID], p)
		if p.status == "OPEN" && r.lots[p.lotID] == nil {
			// No recorded event leads here; keep the row as it stands.
			r.lots[p.lotID] = &lotReplay{id: p.lotID, account: p.account, parent: p.parentLotID, qty: dec(p.qty),
				basis:         marginBasis{dec(p.deposit), dec(p.interest), dec(p.borrow), dec(p.transferred)},
				transferCount: p.transferCount, opened: parseTime(p.opened), fx: dec(p.fx), ruleVersion: p.ruleVersion, ccy: p.ccy}
		}
	}
	for _, id := range sortedKeys(r.lots) {
		if err := r.projectLot(ctx, r.lots[id], rowsOf[id]); err != nil {
			return err
		}
	}
	return nil
}

func (r *marginReplay) projectLot(ctx context.Context, lot *lotReplay, rows []lineageRow) error {
	var open, closed []lineageRow
	for _, p := range rows {
		switch p.status {
		case "OPEN":
			open = append(open, p)
		case "CLOSED":
			closed = append(closed, p)
		}
	}
	for i, p := range closed {
		// The last closed row carries the realized result of the whole lot.
		realized := decimal.Zero
		if i == len(closed)-1 {
			realized = lot.realized
		}
		if _, err := r.tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',realized_pnl_jpy=? WHERE id=?`,
			decs(realized), p.id); err != nil {
			return err
		}
	}
	if len(open) == 0 {
		if !lot.qty.IsPositive() {
			return nil
		}
		return r.insertLotRow(ctx, lot, rows, len(closed) > 0)
	}
	keep := open[0].id
	if lot.qty.IsPositive() {
		realized := lot.realized
		if len(closed) > 0 {
			realized = decimal.Zero
		}
		if _, err := r.tx.ExecContext(ctx, `UPDATE margin_positions SET account_id=?,quantity=?,entry_price=?,deposit_jpy=?,
			accrued_interest_jpy=?,accrued_borrow_jpy=?,transferred_value_jpy=?,transfer_count=?,realized_pnl_jpy=?,
			interest_last_accrued_at=?,lot_id=?,parent_lot_id=?,status='OPEN' WHERE id=?`,
			lot.account, decs(lot.qty), decs(r.entry), decs(lot.basis.deposit), decs(lot.basis.interest), decs(lot.basis.borrow),
			decs(lot.basis.transferred), lot.transferCount, decs(realized), nullTime(lot.lastAccrual), lot.id, lot.parent, keep); err != nil {
			return err
		}
	} else if err := r.closeRow(ctx, keep, lot); err != nil {
		return err
	}
	for _, p := range open[1:] {
		if _, err := r.tx.ExecContext(ctx, `UPDATE orders SET margin_position_id=? WHERE margin_position_id=?`, keep, p.id); err != nil {
			return err
		}
		if _, err := r.tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',
			transferred_value_jpy='0',status='CLOSED',realized_pnl_jpy='0' WHERE id=?`, p.id); err != nil {
			return err
		}
	}
	return nil
}

func (r *marginReplay) closeRow(ctx context.Context, id string, lot *lotReplay) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',
		transferred_value_jpy='0',status='CLOSED',realized_pnl_jpy=?,lot_id=?,parent_lot_id=? WHERE id=?`,
		decs(lot.realized), lot.id, lot.parent, id)
	return err
}

// insertLotRow opens a row for a lot that the replay leaves open but the
// recorded history had closed or never written.
func (r *marginReplay) insertLotRow(ctx context.Context, lot *lotReplay, rows []lineageRow, hasClosed bool) error {
	source, realized := r.rows[0].id, lot.realized
	if len(rows) > 0 {
		source = rows[0].id
	}
	if hasClosed {
		realized = decimal.Zero
	}
	_, err := r.tx.ExecContext(ctx, `INSERT INTO margin_positions(id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
		accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,rule_profile,rule_version,origin_position_id,lot_id,parent_lot_id,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at,interest_last_accrued_at)
		SELECT ?,?,instrument_id,symbol,name,market,currency,side,?,?,fx_rate_open,?,?,?,?,?,?,'OPEN',rule_profile,rule_version,
		COALESCE(NULLIF(origin_position_id,''),id),?,?,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at,? FROM margin_positions WHERE id=?`,
		NewID("mgn"), lot.account, decs(lot.qty), decs(r.entry), decs(lot.basis.deposit), decs(lot.basis.interest), decs(lot.basis.borrow),
		decs(realized), decs(lot.basis.transferred), lot.transferCount, lot.id, lot.parent, nullTime(lot.lastAccrual), source)
	return err
}

// restateCash books what the closes should have paid beyond what they and
// earlier corrections did, and returns the total.
func (r *marginReplay) restateCash(ctx context.Context) (decimal.Decimal, error) {
	total := decimal.Zero
	for _, id := range sortedKeys(r.accounts) {
		if !r.accounts[id].closed {
			continue
		}
		prior, err := sumColumn(ctx, r.tx, `SELECT cash_delta_jpy FROM corporate_action_account_restatements WHERE origin_position_id=? AND account_id=?`, r.origin, id)
		if err != nil {
			return total, err
		}
		adjust := r.accounts[id].cashCorrection().Sub(prior).Round(0)
		if !adjust.IsZero() {
			if err := r.s.addCashTx(ctx, r.tx, id, money.JPY, adjust, "CORPORATE_ACTION_RESTATE", r.action.ID); err != nil {
				return total, err
			}
		}
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO corporate_action_account_restatements(action_id,origin_position_id,account_id,cash_delta_jpy,applied_at)
			VALUES(?,?,?,?,?)`, r.action.ID, r.origin, id, decs(adjust), fmtTime(r.s.now())); err != nil {
			return total, err
		}
		total = total.Add(adjust)
	}
	return total, nil
}

// restateTransfers corrects the value at which positions changed accounts.
func (r *marginReplay) restateTransfers(ctx context.Context) error {
	for _, ref := range sortedKeys(r.transferDeltas) {
		for _, account := range sortedKeys(r.transferDeltas[ref]) {
			applied, err := sumColumn(ctx, r.tx, `SELECT delta_jpy FROM corporate_action_transfer_event_adjustments
				WHERE origin_position_id=? AND transfer_id=? AND account_id=?`, r.origin, ref, account)
			if err != nil {
				return err
			}
			if delta := r.transferDeltas[ref][account].Sub(applied).Round(0); !delta.IsZero() {
				if err := r.restateTransfer(ctx, ref, account, delta); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (r *marginReplay) restateTransfer(ctx context.Context, ref, account string, delta decimal.Decimal) error {
	kind := "TRANSFER_IN"
	if delta.IsNegative() {
		kind = "TRANSFER_OUT"
	}
	now := fmtTime(r.s.now())
	if _, err := r.tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,amount_jpy,instrument_id,quantity,ref_type,ref_id,memo,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("led"), account, kind, money.JPY, delta.String(), delta.String(),
		r.action.InstrumentID, "0", "corporate_action", r.action.ID, "transfer basis restatement", now); err != nil {
		return err
	}
	if _, err := r.tx.ExecContext(ctx, `INSERT INTO corporate_action_transfer_event_adjustments(action_id,origin_position_id,transfer_id,account_id,delta_jpy,applied_at)
		VALUES(?,?,?,?,?,?)`, r.action.ID, r.origin, ref, account, delta.String(), now); err != nil {
		return err
	}
	eventID, err := r.s.transferFlowEventIDTx(ctx, r.tx, account, ref)
	if err != nil || eventID == "" {
		return err
	}
	var facts int
	if err := r.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_flow_margin_facts WHERE event_id=? AND account_id=?`, eventID, account).Scan(&facts); err != nil || facts > 0 {
		return err
	}
	// A flow recorded before margin facts existed: correct it by the delta.
	if _, err := r.tx.ExecContext(ctx, `INSERT INTO performance_flow_adjustments(action_id,origin_position_id,event_id,account_id,before_delta_jpy,after_delta_jpy,applied_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_id,origin_position_id,event_id,account_id) DO UPDATE SET
		after_delta_jpy=excluded.after_delta_jpy, applied_at=excluded.applied_at`,
		r.action.ID, r.origin, eventID, account, "0", delta.String(), now); err != nil {
		return err
	}
	r.affected[account] = true
	return nil
}
