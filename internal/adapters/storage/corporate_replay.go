package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// replayBalance is the temporal spot position for one account. Cost is the
// native cost basis, not the historical unsplit basis.
type replayBalance struct {
	qty    decimal.Decimal
	cost   decimal.Decimal
	tq     decimal.Decimal
	tv     decimal.Decimal
	opened time.Time
}

type replayEvent struct {
	at      time.Time
	prio    int
	seq     int64
	kind    string
	account string
	other   string
	qty     decimal.Decimal
	price   decimal.Decimal
	fee     decimal.Decimal
	ratio   decimal.Decimal
	value   decimal.Decimal
}

// spotReplayTx reconstructs spot quantity, native cost basis and transferred
// quantity from transactions, with every known split applied at its ex-date.
// Trades after the ex-date keep their actual units; they are not multiplied by
// a split discovered later. A holding with no transaction history is left
// untouched by the caller as explicitly unavailable rather than guessed.
func (s *Store) spotReplayTx(ctx context.Context, tx *sql.Tx, instrumentID string) (map[string]replayBalance, error) {
	in, err := s.InstrumentTx(ctx, tx, instrumentID)
	if err != nil {
		return nil, err
	}
	events := []replayEvent{}
	rows, err := tx.QueryContext(ctx, `SELECT ex_date,ratio FROM corporate_actions
		WHERE instrument_id=? AND action_type='SPLIT' ORDER BY ex_date,id`, instrumentID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ex, ratio string
		if err := rows.Scan(&ex, &ratio); err != nil {
			rows.Close()
			return nil, err
		}
		at, err := s.marketLocalStart(in.Market, ex)
		r := dec(ratio)
		if err != nil || !r.IsPositive() || at.After(s.now()) {
			continue
		}
		events = append(events, replayEvent{at: at, prio: 0, kind: "SPLIT", ratio: r})
	}
	rows.Close()

	rows, err = tx.QueryContext(ctx, `SELECT m.account_id,m.kind,m.quantity,m.price,m.created_at,m.operation_seq,
		COALESCE((SELECT f.fee_native FROM fills f WHERE f.order_id=m.ref_id AND f.instrument_id=m.instrument_id ORDER BY f.filled_at LIMIT 1),'0')
		FROM holding_movements m WHERE m.instrument_id=? AND m.kind IN ('BUY','SELL')`, instrumentID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var account, kind, qty, price, created, fee string
		var seq int64
		if err := rows.Scan(&account, &kind, &qty, &price, &created, &seq, &fee); err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, replayEvent{at: parseTime(created), prio: 2, seq: seq, kind: kind, account: account,
			qty: dec(qty), price: dec(price), fee: dec(fee)})
	}
	rows.Close()

	rows, err = tx.QueryContext(ctx, `SELECT t.from_account_id,t.to_account_id,ti.quantity,ti.detail_json,t.created_at,t.operation_seq
		FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
		WHERE ti.kind='SPOT' AND ti.instrument_id=? AND t.status='COMPLETED'`, instrumentID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var from, to, qty, detail, created string
		var seq int64
		if err := rows.Scan(&from, &to, &qty, &detail, &created, &seq); err != nil {
			rows.Close()
			return nil, err
		}
		var meta struct {
			ValueJPY string `json:"valueJpy"`
		}
		_ = json.Unmarshal([]byte(detail), &meta)
		events = append(events, replayEvent{at: parseTime(created), prio: 3, seq: seq, kind: "TRANSFER", account: from, other: to,
			qty: dec(qty), value: dec(meta.ValueJPY)})
	}
	rows.Close()

	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if !a.at.Equal(b.at) {
			return a.at.Before(b.at)
		}
		if (a.kind == "SPLIT") != (b.kind == "SPLIT") {
			return a.kind == "SPLIT"
		}
		if a.seq > 0 && b.seq > 0 && a.seq != b.seq {
			return a.seq < b.seq
		}
		return a.prio < b.prio
	})

	balances := map[string]replayBalance{}
	get := func(account string) replayBalance { return balances[account] }
	put := func(account string, b replayBalance) {
		if b.qty.IsPositive() {
			balances[account] = b
		} else {
			delete(balances, account)
		}
	}
	for _, e := range events {
		switch e.kind {
		case "SPLIT":
			for account, b := range balances {
				b.qty = b.qty.Mul(e.ratio)
				b.tq = b.tq.Mul(e.ratio)
				put(account, b)
			}
		case "BUY":
			b := get(e.account)
			if b.opened.IsZero() {
				b.opened = e.at
			}
			b.qty = b.qty.Add(e.qty)
			b.cost = b.cost.Add(e.qty.Mul(e.price).Add(e.fee))
			put(e.account, b)
		case "SELL":
			b := get(e.account)
			if !b.qty.IsPositive() {
				continue
			}
			sold := e.qty
			if sold.GreaterThan(b.qty) {
				sold = b.qty
			}
			avg := b.cost.Div(b.qty)
			before := b.qty
			b.qty = b.qty.Sub(sold)
			b.cost = b.cost.Sub(avg.Mul(sold))
			if b.tq.IsPositive() {
				if sold.Equal(before) {
					b.tq = decimal.Zero
				} else {
					b.tq = b.tq.Sub(b.tq.Mul(sold).Div(before))
				}
			}
			if b.tv.IsPositive() {
				if sold.Equal(before) {
					b.tv = decimal.Zero
				} else {
					b.tv = b.tv.Sub(b.tv.Mul(sold).Div(before))
				}
			}
			if !b.qty.IsPositive() {
				b.qty, b.cost, b.tq, b.tv = decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
			}
			put(e.account, b)
		case "TRANSFER":
			src := get(e.account)
			if !src.qty.IsPositive() {
				continue
			}
			move := e.qty
			if move.GreaterThan(src.qty) {
				move = src.qty
			}
			avg := src.cost.Div(src.qty)
			before := src.qty
			movedTV := decimal.Zero
			if src.tv.IsPositive() && before.IsPositive() {
				movedTV = src.tv.Mul(move).Div(before)
			}
			src.qty = src.qty.Sub(move)
			src.cost = src.cost.Sub(avg.Mul(move))
			if src.tq.IsPositive() {
				if move.Equal(before) {
					src.tq = decimal.Zero
				} else {
					src.tq = src.tq.Sub(src.tq.Mul(move).Div(before))
				}
			}
			src.tv = src.tv.Sub(movedTV)
			if !src.qty.IsPositive() {
				src.qty, src.cost, src.tq, src.tv = decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
			}
			put(e.account, src)

			dst := get(e.other)
			if dst.opened.IsZero() || (!src.opened.IsZero() && src.opened.Before(dst.opened)) {
				dst.opened = src.opened
			}
			dst.qty = dst.qty.Add(move)
			dst.cost = dst.cost.Add(avg.Mul(move))
			dst.tq = dst.tq.Add(move)
			// The transfer item's value is the authoritative since-transfer
			// basis. Fall back to the replayed proportional basis only if the
			// legacy row has no value.
			if e.value.IsPositive() && move.Equal(e.qty) {
				dst.tv = dst.tv.Add(e.value)
			} else {
				dst.tv = dst.tv.Add(movedTV)
			}
			put(e.other, dst)
		}
	}
	return balances, nil
}

// reconcileSpotSplitTx sets current spot holdings to the temporal replay
// result. Existing holdings for an instrument with no replayable history are
// left untouched (unavailable), never guessed or blanket-multiplied.
func (s *Store) spotSplitFactorTx(ctx context.Context, tx *sql.Tx, instrumentID string, at time.Time, appliedOnly bool) (decimal.Decimal, error) {
	in, err := s.InstrumentTx(ctx, tx, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ex_date,ratio,applied_at FROM corporate_actions
		WHERE instrument_id=? AND action_type='SPLIT'`, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	factor := decimal.NewFromInt(1)
	for rows.Next() {
		var ex, ratio string
		var applied sql.NullString
		if err := rows.Scan(&ex, &ratio, &applied); err != nil {
			return decimal.Zero, err
		}
		effective, err := s.marketLocalStart(in.Market, ex)
		if err != nil || effective.After(at) {
			continue
		}
		if appliedOnly && !applied.Valid {
			continue
		}
		r := dec(ratio)
		if r.IsPositive() {
			factor = factor.Mul(r)
		}
	}
	return factor, rows.Err()
}

// spotQtyAtSeqTx reconstructs the canonical spot quantity at a recorded flow
// boundary. movementSeq freezes the movement rows that existed at that flow, so
// a later sale/buy cannot leak into an earlier boundary.
func (s *Store) spotQtyAtSeqTx(ctx context.Context, tx *sql.Tx, instrumentID, accountID string, at time.Time, movementSeq int64) (decimal.Decimal, error) {
	in, err := s.InstrumentTx(ctx, tx, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	events := []replayEvent{}
	rows, err := tx.QueryContext(ctx, `SELECT ex_date,ratio FROM corporate_actions
		WHERE instrument_id=? AND action_type='SPLIT'`, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	for rows.Next() {
		var ex, ratio string
		if err := rows.Scan(&ex, &ratio); err != nil {
			rows.Close()
			return decimal.Zero, err
		}
		effective, err := s.marketLocalStart(in.Market, ex)
		r := dec(ratio)
		if err == nil && r.IsPositive() && !effective.After(at) {
			events = append(events, replayEvent{at: effective, prio: 0, kind: "SPLIT", ratio: r})
		}
	}
	rows.Close()
	mrows, err := tx.QueryContext(ctx, `SELECT account_id,kind,quantity,created_at FROM holding_movements
		WHERE instrument_id=? AND rowid<=? AND kind IN ('BUY','SELL','TRANSFER_IN','TRANSFER_OUT')`, instrumentID, movementSeq)
	if err != nil {
		return decimal.Zero, err
	}
	for mrows.Next() {
		var account, kind, qty, created string
		if err := mrows.Scan(&account, &kind, &qty, &created); err != nil {
			mrows.Close()
			return decimal.Zero, err
		}
		events = append(events, replayEvent{at: parseTime(created), prio: 2, kind: kind, account: account, qty: dec(qty)})
	}
	mrows.Close()
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].at.Equal(events[j].at) {
			return events[i].prio < events[j].prio
		}
		return events[i].at.Before(events[j].at)
	})
	balances := map[string]decimal.Decimal{}
	for _, e := range events {
		switch e.kind {
		case "SPLIT":
			for account, q := range balances {
				balances[account] = q.Mul(e.ratio)
			}
		case "BUY", "TRANSFER_IN", "TRANSFER_OUT":
			balances[e.account] = balances[e.account].Add(e.qty)
		case "SELL":
			balances[e.account] = balances[e.account].Sub(e.qty)
		}
	}
	return balances[accountID], nil
}

func (s *Store) reconcileSpotSplitTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	balances, err := s.spotReplayTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return 0, err
	}
	in, err := s.InstrumentTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,account_id,quantity,avg_cost,cost_basis_native,transferred_quantity,transferred_value_jpy,opened_at
		FROM holdings WHERE instrument_id=?`, a.InstrumentID)
	if err != nil {
		return 0, err
	}
	type existingHold struct {
		id, account, qty, avg, basis, tq, tv, opened string
	}
	existing := map[string]existingHold{}
	for rows.Next() {
		var h existingHold
		if err := rows.Scan(&h.id, &h.account, &h.qty, &h.avg, &h.basis, &h.tq, &h.tv, &h.opened); err != nil {
			rows.Close()
			return 0, err
		}
		existing[h.account] = h
	}
	rows.Close()
	historyAccounts := map[string]bool{}
	hrows, err := tx.QueryContext(ctx, `SELECT DISTINCT account_id FROM holding_movements WHERE instrument_id=?
		UNION SELECT from_account_id FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
			WHERE ti.kind='SPOT' AND ti.instrument_id=?
		UNION SELECT to_account_id FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
			WHERE ti.kind='SPOT' AND ti.instrument_id=?`, a.InstrumentID, a.InstrumentID, a.InstrumentID)
	if err != nil {
		return 0, err
	}
	for hrows.Next() {
		var account string
		if err := hrows.Scan(&account); err != nil {
			hrows.Close()
			return 0, err
		}
		historyAccounts[account] = true
	}
	hrows.Close()

	n := 0
	projectAccounts := map[string]bool{}
	for account := range existing {
		projectAccounts[account] = true
	}
	for account := range balances {
		projectAccounts[account] = true
	}
	for account := range projectAccounts {
		b, ok := balances[account]
		if !ok {
			b = replayBalance{}
		}
		if !b.qty.IsPositive() {
			if h, exists := existing[account]; exists && historyAccounts[account] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM holdings WHERE id=?`, h.id); err != nil {
					return n, err
				}
				if err := s.recordApplicationTx(ctx, tx, a.ID, "HOLDING", h.id, account, h.qty, "0", h.avg, "0"); err != nil {
					return n, err
				}
				n++
			}
			continue
		}
		avg := b.cost.Div(b.qty)
		if avg.IsNegative() {
			avg = decimal.Zero
			b.cost = decimal.Zero
		}
		tq := b.tq
		if tq.GreaterThan(b.qty) {
			tq = b.qty
		}
		if h, ok := existing[account]; ok {
			if h.qty == decs(b.qty) && h.avg == decs(avg) && h.basis == decs(b.cost) && h.tq == decs(tq) && h.tv == decs(b.tv) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,avg_cost=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,updated_at=? WHERE id=?`,
				decs(b.qty), decs(avg), decs(b.cost), decs(tq), decs(b.tv), fmtTime(s.now()), h.id); err != nil {
				return n, err
			}
			if err := s.recordApplicationTx(ctx, tx, a.ID, "HOLDING", h.id, account, h.qty, decs(b.qty), h.avg, decs(avg)); err != nil {
				return n, err
			}
			n++
			continue
		}
		opened := b.opened
		if opened.IsZero() {
			opened, _ = time.Parse("2006-01-02", a.ExDate)
		}
		id := NewID("hld")
		count := 0
		if tq.IsPositive() {
			count = 1
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,
			transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, account, in.ID, in.LocalSymbol, in.Name, in.Market, in.Currency,
			decs(b.qty), decs(avg), decs(b.cost), decs(b.tv), decs(tq), count, fmtTime(opened), fmtTime(s.now())); err != nil {
			return n, err
		}
		if err := s.recordApplicationTx(ctx, tx, a.ID, "HOLDING", id, account, "0", decs(b.qty), "0", decs(avg)); err != nil {
			return n, err
		}
		n++
	}
	frows, err := tx.QueryContext(ctx, `SELECT f.event_id,f.account_id,f.before_qty,f.after_qty,f.price,f.fx_rate,f.split_factor,f.movement_seq,
		e.kind,e.ref_id,e.occurred_at FROM performance_flow_spot_facts f
		JOIN performance_flow_events e ON e.id=f.event_id WHERE f.instrument_id=?`, a.InstrumentID)
	if err != nil {
		return n, err
	}
	type spotBoundary struct {
		eventID, account, kind, ref, at, before, after, price, fx, factor string
		movementSeq                                                       int64
	}
	bounds := []spotBoundary{}
	for frows.Next() {
		var b spotBoundary
		if err := frows.Scan(&b.eventID, &b.account, &b.before, &b.after, &b.price, &b.fx, &b.factor, &b.movementSeq, &b.kind, &b.ref, &b.at); err != nil {
			frows.Close()
			return n, err
		}
		bounds = append(bounds, b)
	}
	frows.Close()
	affected := map[string]bool{}
	for _, b := range bounds {
		eventAt := parseTime(b.at)
		beforeQty, afterQty := decimal.Zero, decimal.Zero
		fromSeq := b.movementSeq > 0
		if fromSeq {
			afterQty, err = s.spotQtyAtSeqTx(ctx, tx, a.InstrumentID, b.account, eventAt, b.movementSeq)
			if err != nil {
				return n, err
			}
			beforeQty = afterQty
		} else {
			canonicalFactor, err := s.spotSplitFactorTx(ctx, tx, a.InstrumentID, eventAt, false)
			if err != nil {
				return n, err
			}
			recordedFactor := dec(b.factor)
			if !recordedFactor.IsPositive() {
				recordedFactor = decimal.NewFromInt(1)
			}
			factor := canonicalFactor.Div(recordedFactor)
			beforeQty = dec(b.before).Mul(factor)
			afterQty = dec(b.after).Mul(factor)
		}
		if b.kind == "TRANSFER" && b.ref != "" {
			trows, err := tx.QueryContext(ctx, `SELECT t.from_account_id,t.to_account_id,ti.quantity
				FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
				WHERE t.id=? AND ti.kind='SPOT' AND ti.instrument_id=?`, b.ref, a.InstrumentID)
			if err != nil {
				return n, err
			}
			move := decimal.Zero
			match := false
			for trows.Next() {
				var from, to, qty string
				if err := trows.Scan(&from, &to, &qty); err != nil {
					trows.Close()
					return n, err
				}
				if from == b.account || to == b.account {
					move = move.Add(dec(qty))
					match = true
				}
			}
			trows.Close()
			if match {
				// The transfer direction is resolved by the row's account:
				// source reduces, destination increases by the actual units,
				// never by the split factor applied to the transferred units.
				var from, to string
				_ = tx.QueryRowContext(ctx, `SELECT from_account_id,to_account_id FROM transfers WHERE id=?`, b.ref).Scan(&from, &to)
				if fromSeq {
					if b.account == from {
						beforeQty = afterQty.Add(move)
					} else if b.account == to {
						beforeQty = afterQty.Sub(move)
					}
				} else if b.account == from {
					afterQty = beforeQty.Sub(move)
				} else if b.account == to {
					afterQty = beforeQty.Add(move)
				}
			}
		}
		price, fx := dec(b.price), dec(b.fx)
		if !fx.IsPositive() {
			fx = decimal.NewFromInt(1)
		}
		targetBefore := beforeQty.Sub(dec(b.before)).Mul(price).Mul(fx)
		targetAfter := afterQty.Sub(dec(b.after)).Mul(price).Mul(fx)
		ok, err := s.recordFlowAdjustmentTx(ctx, tx, a.ID, "spot:"+a.InstrumentID, b.eventID, b.account, targetBefore, targetAfter)
		if err != nil {
			return n, err
		}
		if ok {
			affected[b.account] = true
		}
	}
	for account := range affected {
		if err := s.rebuildPerformanceTx(ctx, tx, account); err != nil {
			return n, err
		}
	}
	return n, nil
}

type marginReduction struct {
	at           time.Time
	kind         string
	qty          decimal.Decimal
	price        decimal.Decimal
	fx           decimal.Decimal
	fee          decimal.Decimal
	recordedCash decimal.Decimal
}

// reconcileMarginSplitTx reconstructs an open margin position from its current
// row plus post-event close/partial-transfer events. The position retains its
// identity (account, side, original opened date). A split is applied at the
// market-local ex-date before replaying event-time reductions; post-event
// trade units are not multiplied.
func (s *Store) reconcileMarginSplitTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	effective, err := s.actionEffectiveStart(ctx, tx, a)
	if err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,account_id,side,status,quantity,entry_price,deposit_jpy,accrued_interest_jpy,accrued_borrow_jpy,
		realized_pnl_jpy,transferred_value_jpy,transfer_count,opened_at,original_opened_at
		FROM margin_positions WHERE instrument_id=? AND status IN ('OPEN','CLOSED')`, a.InstrumentID)
	if err != nil {
		return 0, err
	}
	type marginRow struct {
		id, account, side, status, qty, entry, deposit, ai, ab, realized, tv, opened, original string
		count                                                                                  int
	}
	ps := []marginRow{}
	for rows.Next() {
		var p marginRow
		if err := rows.Scan(&p.id, &p.account, &p.side, &p.status, &p.qty, &p.entry, &p.deposit, &p.ai, &p.ab,
			&p.realized, &p.tv, &p.count, &p.opened, &p.original); err != nil {
			rows.Close()
			return 0, err
		}
		ps = append(ps, p)
	}
	rows.Close()
	n := 0
	for _, p := range ps {
		if !parseTime(p.original).Before(effective) {
			continue
		}
		ok, err := s.appliedEntityTx(ctx, tx, a.ID, "MARGIN", p.id)
		if err != nil {
			return n, err
		}
		if ok {
			continue
		}
		// A partial transfer after the ex-date created this destination
		// position from post-event units. Its quantity is already post-split;
		// only basis/collateral per share need the split divisor.
		var destination int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
			WHERE ti.kind='MARGIN' AND t.status='COMPLETED' AND t.created_at>? AND json_extract(ti.detail_json,'$.newPositionId')=?`,
			fmtTime(effective), p.id).Scan(&destination)
		oldEntry, curQty, curDeposit := dec(p.entry), dec(p.qty), dec(p.deposit)
		curAI, curAB, curRealized := dec(p.ai), dec(p.ab), dec(p.realized)
		closed := p.status == "CLOSED"
		if destination > 0 && !closed {
			newEntry := oldEntry.Div(a.Ratio)
			newDeposit := curDeposit.Div(a.Ratio)
			newAI := curAI.Div(a.Ratio)
			newAB := curAB.Div(a.Ratio)
			if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET entry_price=?,deposit_jpy=?,accrued_interest_jpy=?,accrued_borrow_jpy=? WHERE id=?`,
				decs(newEntry), decs(newDeposit), decs(newAI), decs(newAB), p.id); err != nil {
				return n, err
			}
			if err := s.recordApplicationTx(ctx, tx, a.ID, "MARGIN", p.id, p.account, p.qty, p.qty, p.entry, decs(newEntry)); err != nil {
				return n, err
			}
			n++
			continue
		}
		reductions := []marginReduction{}
		crows, err := tx.QueryContext(ctx, `SELECT f.quantity,f.price,f.fx_rate,f.filled_at,f.fee_jpy,f.settled_amount_jpy FROM fills f
			JOIN orders o ON o.id=f.order_id
			WHERE o.margin_position_id=? AND f.product='MARGIN' AND f.effect='CLOSE' AND f.filled_at>?`, p.id, fmtTime(effective))
		if err != nil {
			return n, err
		}
		for crows.Next() {
			var qty, price, fx, at, fee, cash string
			if err := crows.Scan(&qty, &price, &fx, &at, &fee, &cash); err != nil {
				crows.Close()
				return n, err
			}
			reductions = append(reductions, marginReduction{at: parseTime(at), kind: "CLOSE", qty: dec(qty), price: dec(price), fx: dec(fx),
				fee: dec(fee), recordedCash: dec(cash)})
		}
		crows.Close()
		trows, err := tx.QueryContext(ctx, `SELECT ti.quantity,t.created_at FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
			WHERE ti.kind='MARGIN' AND ti.margin_position_id=? AND ti.instrument_id=? AND t.status='COMPLETED'
			AND t.from_account_id=? AND t.created_at>?`, p.id, a.InstrumentID, p.account, fmtTime(effective))
		if err != nil {
			return n, err
		}
		for trows.Next() {
			var qty, at string
			if err := trows.Scan(&qty, &at); err != nil {
				trows.Close()
				return n, err
			}
			reductions = append(reductions, marginReduction{at: parseTime(at), kind: "TRANSFER_OUT", qty: dec(qty)})
		}
		trows.Close()
		sort.SliceStable(reductions, func(i, j int) bool { return reductions[i].at.Before(reductions[j].at) })
		// Reverse the recorded post-event reductions to recover collateral and
		// accrued costs at the ex-date. The reverse of a proportional release
		// is d_before = d_after * q_before/q_after.
		deposit, ai, ab := curDeposit, curAI, curAB
		var total decimal.Decimal
		if closed {
			// A closed row has no current deposit/quantity to reverse. The
			// opening fill and its MARGIN_OPEN ledger entry are authoritative,
			// including any pre-event partial closes before the split.
			openQty, openPrice, openDeposit, _ := s.openingMarginTx(ctx, tx, p.id, a.InstrumentID, p.side, p.opened, p.account)
			if !openQty.IsPositive() {
				continue
			}
			oldEntry = openPrice
			total, deposit, ai, ab = openQty, openDeposit, decimal.Zero, decimal.Zero
			realizedPre := decimal.Zero
			preRows, err := tx.QueryContext(ctx, `SELECT f.quantity,f.price,f.fx_rate FROM fills f
				LEFT JOIN orders o ON o.id=f.order_id
				WHERE (f.margin_position_id=? OR o.margin_position_id=?) AND f.product='MARGIN' AND f.effect='CLOSE' AND f.filled_at<?
				ORDER BY f.filled_at,f.id`, p.id, p.id, fmtTime(effective))
			if err != nil {
				return n, err
			}
			type preClose struct{ qty, price, fx string }
			pres := []preClose{}
			for preRows.Next() {
				var pc preClose
				if err := preRows.Scan(&pc.qty, &pc.price, &pc.fx); err != nil {
					preRows.Close()
					return n, err
				}
				pres = append(pres, pc)
			}
			preRows.Close()
			for _, pc := range pres {
				q := dec(pc.qty)
				if q.GreaterThan(total) {
					q = total
				}
				if total.IsPositive() && q.IsPositive() {
					deposit = deposit.Sub(deposit.Mul(q).Div(total))
					total = total.Sub(q)
				}
				fx := dec(pc.fx)
				if !fx.IsPositive() {
					fx = decimal.NewFromInt(1)
				}
				pnl := openPrice.Sub(dec(pc.price)).Mul(q)
				if p.side == "SHORT" {
					pnl = pnl.Neg()
				}
				realizedPre = realizedPre.Add(pnl.Mul(fx))
			}
			curRealized = realizedPre
			if !total.IsPositive() {
				continue
			}
		} else {
			total = curQty
			for _, r := range reductions {
				total = total.Add(r.qty)
			}
			if !total.IsPositive() {
				continue
			}
			qAfter := curQty
			for i := len(reductions) - 1; i >= 0; i-- {
				qBefore := qAfter.Add(reductions[i].qty)
				if qAfter.IsPositive() && qBefore.IsPositive() {
					deposit = deposit.Mul(qBefore).Div(qAfter)
					ai = ai.Mul(qBefore).Div(qAfter)
					ab = ab.Mul(qBefore).Div(qAfter)
				}
				qAfter = qBefore
			}
		}
		qty := total.Mul(a.Ratio)
		entry := oldEntry.Div(a.Ratio)
		realized := curRealized
		openingFold := closed
		correctCash := decimal.Zero
		recordedCash := decimal.Zero
		for _, r := range reductions {
			q := r.qty
			if q.GreaterThan(qty) {
				q = qty
			}
			depositRelease, aiRelease, abRelease := decimal.Zero, decimal.Zero, decimal.Zero
			if qty.IsPositive() && q.IsPositive() {
				depositRelease = deposit.Mul(q).Div(qty)
				aiRelease = ai.Mul(q).Div(qty)
				abRelease = ab.Mul(q).Div(qty)
				deposit = deposit.Sub(depositRelease)
				ai = ai.Sub(aiRelease)
				ab = ab.Sub(abRelease)
				qty = qty.Sub(q)
			}
			if r.kind == "CLOSE" {
				fx := r.fx
				if !fx.IsPositive() {
					fx = decimal.NewFromInt(1)
				}
				// Chronological replay values the close against the split-adjusted
				// entry. The executed close cash is restated by the same amount so
				// cash + collateral remains economically unchanged.
				diff := oldEntry.Sub(entry).Mul(r.qty)
				if p.side == "SHORT" {
					diff = diff.Neg()
				}
				correctRealized := decimal.Zero
				if p.side == "SHORT" {
					correctRealized = entry.Sub(r.price).Mul(r.qty).Mul(fx)
				} else {
					correctRealized = r.price.Sub(entry).Mul(r.qty).Mul(fx)
				}
				if openingFold {
					realized = realized.Add(correctRealized)
				} else {
					realized = realized.Add(diff.Mul(fx))
				}
				correctCash = correctCash.Add(depositRelease).Add(correctRealized).Sub(aiRelease).Sub(abRelease).Sub(r.fee)
				recordedCash = recordedCash.Add(r.recordedCash)
			}
		}
		if !qty.IsPositive() {
			qty, deposit, ai, ab = decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
		}
		if closed {
			// Keep the old row CLOSED as immutable history. Correct its
			// realized basis; if real split-adjusted shares remain after the
			// recorded closes, create a successor OPEN row rather than
			// resurrecting the closed row.
			if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET realized_pnl_jpy=? WHERE id=?`, decs(realized), p.id); err != nil {
				return n, err
			}
			if qty.IsPositive() {
				sid := NewID("mgn")
				_, err := tx.ExecContext(ctx, `INSERT INTO margin_positions(id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
					accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,rule_profile,rule_version,origin_position_id,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at)
					SELECT ?,account_id,instrument_id,symbol,name,market,currency,?,?,?,fx_rate_open,?,?,?,'0','0','0','OPEN',rule_profile,rule_version,
					COALESCE(NULLIF(origin_position_id,''),id),open_order_id,open_fill_id,lineage_state,?,? FROM margin_positions WHERE id=?`,
					sid, p.side, decs(qty), decs(entry), decs(deposit), decs(ai), decs(ab), p.opened, p.original, p.id)
				if err != nil {
					return n, err
				}
				if err := s.recordApplicationTx(ctx, tx, a.ID, "MARGIN_SUCCESSOR", sid, p.account, "0", decs(qty), p.entry, decs(entry)); err != nil {
					return n, err
				}
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET quantity=?,entry_price=?,deposit_jpy=?,accrued_interest_jpy=?,accrued_borrow_jpy=?,realized_pnl_jpy=? WHERE id=?`,
			decs(qty), decs(entry), decs(deposit), decs(ai), decs(ab), decs(realized), p.id); err != nil {
			return n, err
		}
		if adj := correctCash.Sub(recordedCash); !adj.IsZero() {
			if err := s.addCashTx(ctx, tx, p.account, money.JPY, adj.Round(0), "CORPORATE_ACTION_RESTATE", a.ID); err != nil {
				return n, err
			}
		}
		if err := s.recordApplicationTx(ctx, tx, a.ID, "MARGIN", p.id, p.account, p.qty, decs(qty), p.entry, decs(entry)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// openingMarginTx returns the original opening quantity, price and deposit
// for a position lineage. Exact fill/order links are used first; legacy rows
// require a unique match within the same account and timestamps, otherwise the
// lineage is explicitly unavailable rather than borrowing another account.
func (s *Store) openingMarginTx(ctx context.Context, tx *sql.Tx, positionID, instrumentID, side, opened, account string) (decimal.Decimal, decimal.Decimal, decimal.Decimal, string) {
	var openFillID string
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(open_fill_id,'') FROM margin_positions WHERE id=?`, positionID).Scan(&openFillID)
	var orderID, qty, price, fee string
	if openFillID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT account_id,order_id,quantity,price,fee_jpy FROM fills WHERE id=?`, openFillID).Scan(&account, &orderID, &qty, &price, &fee); err != nil {
			openFillID = ""
		}
	}
	if openFillID == "" {
		fillSide := "BUY"
		if side == "SHORT" {
			fillSide = "SELL"
		}
		var count int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM fills WHERE account_id=? AND instrument_id=? AND product='MARGIN' AND effect='OPEN' AND side=? AND filled_at=?`,
			account, instrumentID, fillSide, opened).Scan(&count)
		if count != 1 {
			return decimal.Zero, decimal.Zero, decimal.Zero, ""
		}
		if err := tx.QueryRowContext(ctx, `SELECT account_id,order_id,quantity,price,fee_jpy FROM fills WHERE account_id=? AND instrument_id=? AND product='MARGIN' AND effect='OPEN' AND side=? AND filled_at=?`,
			account, instrumentID, fillSide, opened).Scan(&account, &orderID, &qty, &price, &fee); err != nil {
			return decimal.Zero, decimal.Zero, decimal.Zero, ""
		}
	}
	deposit := decimal.Zero
	var amount string
	if err := tx.QueryRowContext(ctx, `SELECT amount FROM ledger_entries WHERE kind='MARGIN_OPEN' AND ref_id=? ORDER BY created_at LIMIT 1`, orderID).Scan(&amount); err == nil {
		deposit = dec(amount).Neg().Sub(dec(fee))
	}
	if deposit.IsNegative() {
		deposit = decimal.Zero
	}
	return dec(qty), dec(price), deposit, account
}

// reconcileMarginLineagesTx folds every audit event of an economic lineage
// (opening -> pre-event closes/transfers -> all effective splits -> post-event
// closes) into one canonical projection. It never treats a CLOSED row and its
// successor as independent origins.
func (s *Store) reconcileMarginLineagesTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	effective, err := s.actionEffectiveStart(ctx, tx, a)
	if err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT COALESCE(NULLIF(origin_position_id,''),id) FROM margin_positions
		WHERE instrument_id=? AND original_opened_at<?`, a.InstrumentID, fmtTime(effective))
	if err != nil {
		return 0, err
	}
	origins := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		origins = append(origins, id)
	}
	rows.Close()
	n := 0
	for _, origin := range origins {
		var applied int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM corporate_action_lineage_applications WHERE action_id=? AND origin_position_id=?`, a.ID, origin).Scan(&applied)
		if applied > 0 {
			continue
		}
		type lrow struct {
			id, account, side, status, qty, entry, deposit, ai, ab, realized, tv, opened, lastAccrual, lotID, parentLotID string
			ccy, ruleVersion, fx                                                                                          string
			transferCount                                                                                                 int
		}
		prows, err := tx.QueryContext(ctx, `SELECT id,account_id,side,status,quantity,entry_price,deposit_jpy,accrued_interest_jpy,accrued_borrow_jpy,
			realized_pnl_jpy,transferred_value_jpy,opened_at,COALESCE(interest_last_accrued_at,''),COALESCE(NULLIF(lot_id,''),id),COALESCE(parent_lot_id,''),transfer_count,
			currency,rule_version,fx_rate_open
			FROM margin_positions WHERE COALESCE(NULLIF(origin_position_id,''),id)=? ORDER BY original_opened_at,id`, origin)
		if err != nil {
			return n, err
		}
		ls := []lrow{}
		for prows.Next() {
			var p lrow
			if err := prows.Scan(&p.id, &p.account, &p.side, &p.status, &p.qty, &p.entry, &p.deposit, &p.ai, &p.ab, &p.realized, &p.tv, &p.opened, &p.lastAccrual, &p.lotID, &p.parentLotID, &p.transferCount, &p.ccy, &p.ruleVersion, &p.fx); err != nil {
				prows.Close()
				return n, err
			}
			ls = append(ls, p)
		}
		prows.Close()
		if len(ls) == 0 {
			continue
		}
		rep := ls[0]
		openQty, openPrice, openDeposit, openAccount := s.openingMarginTx(ctx, tx, rep.id, a.InstrumentID, rep.side, rep.opened, rep.account)
		if !openQty.IsPositive() {
			continue
		}
		rowLotID := map[string]string{}
		for _, p := range ls {
			lotID := p.lotID
			if lotID == "" {
				lotID = p.id
			}
			rowLotID[p.id] = lotID
		}
		ids := make([]string, 0, len(ls))
		args := make([]any, 0, len(ls))
		for _, p := range ls {
			ids = append(ids, p.id)
			args = append(args, p.id)
		}
		ph := ""
		for i := range ids {
			if i > 0 {
				ph += ","
			}
			ph += "?"
		}
		eventTouch := fmtTime(s.now())
		_ = eventTouch
		type event struct {
			at                        time.Time
			prio                      int
			seq                       int64
			kind, account, other, ref string
			lotID, newLotID           string
			eventID                   string
			qty, price, fx, fee, cash decimal.Decimal
			interest, borrow, amount  decimal.Decimal
			value                     decimal.Decimal
			ratio                     decimal.Decimal
			hasValue                  bool
			factBefore, factAfter     decimal.Decimal
			cashBaked                 decimal.Decimal
		}
		events := []event{}
		transferRefs := map[string]bool{}
		openedAt := parseTime(rep.opened)
		srows, err := tx.QueryContext(ctx, `SELECT ex_date,ratio FROM corporate_actions WHERE instrument_id=? AND action_type='SPLIT' ORDER BY ex_date,id`, a.InstrumentID)
		if err != nil {
			return n, err
		}
		in, _ := s.InstrumentTx(ctx, tx, a.InstrumentID)
		for srows.Next() {
			var ex, ratio string
			if err := srows.Scan(&ex, &ratio); err != nil {
				srows.Close()
				return n, err
			}
			at, err := s.marketLocalStart(in.Market, ex)
			r := dec(ratio)
			if err == nil && r.IsPositive() && at.After(openedAt) && !at.After(s.now()) {
				events = append(events, event{at: at, prio: 0, kind: "SPLIT", ratio: r})
			}
		}
		srows.Close()
		crows, err := tx.QueryContext(ctx, `SELECT f.account_id,f.quantity,f.price,f.fx_rate,f.fee_jpy,f.settled_amount_jpy,f.filled_at,f.operation_seq,f.margin_position_id
			FROM fills f LEFT JOIN orders o ON o.id=f.order_id
			WHERE f.product='MARGIN' AND f.effect='CLOSE' AND (f.margin_position_id IN (`+ph+`) OR o.margin_position_id IN (`+ph+`))
			ORDER BY f.filled_at,f.id`, append(args, args...)...)
		if err != nil {
			return n, err
		}
		for crows.Next() {
			var account, qty, price, fx, fee, cash, at, positionID string
			var seq int64
			if err := crows.Scan(&account, &qty, &price, &fx, &fee, &cash, &at, &seq, &positionID); err != nil {
				crows.Close()
				return n, err
			}
			events = append(events, event{at: parseTime(at), prio: 2, seq: seq, kind: "CLOSE", account: account,
				lotID: rowLotID[positionID], qty: dec(qty), price: dec(price), fx: dec(fx), fee: dec(fee), cash: dec(cash)})
		}
		crows.Close()
		trows, err := tx.QueryContext(ctx, `SELECT t.id,t.from_account_id,t.to_account_id,ti.quantity,ti.detail_json,t.created_at,t.operation_seq,ti.margin_position_id,COALESCE(json_extract(ti.detail_json,'$.newPositionId'),'') FROM transfer_items ti
			JOIN transfers t ON t.id=ti.transfer_id WHERE ti.kind='MARGIN' AND t.status='COMPLETED'
			AND (ti.margin_position_id IN (`+ph+`) OR json_extract(ti.detail_json,'$.newPositionId') IN (`+ph+`))`,
			append(args, args...)...)
		if err != nil {
			return n, err
		}
		for trows.Next() {
			var ref, from, to, qty, detail, at, sourcePositionID, newPositionID string
			var seq int64
			if err := trows.Scan(&ref, &from, &to, &qty, &detail, &at, &seq, &sourcePositionID, &newPositionID); err != nil {
				trows.Close()
				return n, err
			}
			var meta struct {
				ValueJPY string `json:"valueJpy"`
				Price    string `json:"price"`
				FXRate   string `json:"fxRate"`
			}
			_ = json.Unmarshal([]byte(detail), &meta)
			transferRefs[ref] = true
			events = append(events, event{at: parseTime(at), prio: 1, seq: seq, kind: "TRANSFER", account: from, other: to, ref: ref,
				lotID: rowLotID[sourcePositionID], newLotID: rowLotID[newPositionID], qty: dec(qty),
				value: dec(meta.ValueJPY), hasValue: meta.ValueJPY != "", price: dec(meta.Price), fx: dec(meta.FXRate)})
		}
		trows.Close()
		originAccounts := map[string]bool{}
		for _, p := range ls {
			originAccounts[p.account] = true
		}
		orows, err := tx.QueryContext(ctx, `SELECT account_id FROM margin_origin_accounts WHERE origin_position_id=?`, origin)
		if err != nil {
			return n, err
		}
		for orows.Next() {
			var account string
			if err := orows.Scan(&account); err != nil {
				orows.Close()
				return n, err
			}
			originAccounts[account] = true
		}
		orows.Close()
		acctIDs := make([]string, 0, len(originAccounts))
		acctArgs := make([]any, 0, len(originAccounts))
		for account := range originAccounts {
			acctIDs = append(acctIDs, account)
			acctArgs = append(acctArgs, account)
		}
		acctPH := ""
		for i := range acctIDs {
			if i > 0 {
				acctPH += ","
			}
			acctPH += "?"
		}
		if acctPH != "" {
			frows, err := tx.QueryContext(ctx, `SELECT e.id,e.account_id,e.kind,e.ref_id,e.occurred_at,e.operation_seq FROM performance_flow_events e
				WHERE e.account_id IN (`+acctPH+`) ORDER BY e.occurred_at,e.rowid`, acctArgs...)
			if err != nil {
				return n, err
			}
			type boundaryRow struct {
				eventID, account, kind, ref, at string
				seq                             int64
			}
			brows := []boundaryRow{}
			for frows.Next() {
				var b boundaryRow
				if err := frows.Scan(&b.eventID, &b.account, &b.kind, &b.ref, &b.at, &b.seq); err != nil {
					frows.Close()
					return n, err
				}
				brows = append(brows, b)
			}
			frows.Close()
			for _, b := range brows {
				if b.kind == "TRANSFER" && transferRefs[b.ref] {
					continue
				}
				var before, after, price, fx, baked string
				err := tx.QueryRowContext(ctx, `SELECT before_jpy,after_jpy,price,fx_rate,cash_baked_jpy
					FROM performance_flow_margin_facts WHERE event_id=? AND account_id=? AND origin_position_id=?`,
					b.eventID, b.account, origin).Scan(&before, &after, &price, &fx, &baked)
				if err == sql.ErrNoRows {
					continue
				}
				if err != nil {
					return n, err
				}
				events = append(events, event{at: parseTime(b.at), prio: 2, seq: b.seq, kind: "BOUNDARY", account: b.account, eventID: b.eventID,
					factBefore: dec(before), factAfter: dec(after), price: dec(price), fx: dec(fx), cashBaked: dec(baked)})
			}
		}
		arows, err := tx.QueryContext(ctx, `SELECT id,account_id,interest_jpy,borrow_jpy,accrued_at,operation_seq,position_id FROM margin_accrual_events WHERE position_id IN (`+ph+`)`, args...)
		if err != nil {
			return n, err
		}
		for arows.Next() {
			var eventID, account, interest, borrow, at, positionID string
			var seq int64
			if err := arows.Scan(&eventID, &account, &interest, &borrow, &at, &seq, &positionID); err != nil {
				arows.Close()
				return n, err
			}
			events = append(events, event{at: parseTime(at), prio: 1, seq: seq, kind: "ACCRUAL", account: account,
				eventID: eventID, lotID: rowLotID[positionID], interest: dec(interest), borrow: dec(borrow)})
		}
		arows.Close()
		cerows, err := tx.QueryContext(ctx, `SELECT account_id,amount_jpy,event_at,operation_seq,position_id FROM margin_collateral_events WHERE position_id IN (`+ph+`)`, args...)
		if err != nil {
			return n, err
		}
		for cerows.Next() {
			var account, amount, at, positionID string
			var seq int64
			if err := cerows.Scan(&account, &amount, &at, &seq, &positionID); err != nil {
				cerows.Close()
				return n, err
			}
			events = append(events, event{at: parseTime(at), prio: 3, seq: seq, kind: "COLLATERAL", account: account,
				lotID: rowLotID[positionID], amount: dec(amount)})
		}
		cerows.Close()
		sort.SliceStable(events, func(i, j int) bool {
			a, b := events[i], events[j]
			if !a.at.Equal(b.at) {
				return a.at.Before(b.at)
			}
			if (a.kind == "SPLIT") != (b.kind == "SPLIT") {
				return a.kind == "SPLIT"
			}
			if a.seq > 0 && b.seq > 0 && a.seq != b.seq {
				return a.seq < b.seq
			}
			return a.prio < b.prio
		})
		parts := map[string]decimal.Decimal{openAccount: openQty}
		deposits := map[string]decimal.Decimal{openAccount: openDeposit}
		realizedBy := map[string]decimal.Decimal{}
		interestBy := map[string]decimal.Decimal{}
		borrowBy := map[string]decimal.Decimal{}
		transferredBy := map[string]decimal.Decimal{}
		transferCountBy := map[string]int{}
		flowEventBy := map[string]map[string]decimal.Decimal{}
		lastAccrualBy := map[string]time.Time{}
		for _, p := range ls {
			if t := parseTime(p.lastAccrual); t.After(lastAccrualBy[p.account]) {
				lastAccrualBy[p.account] = t
			}
		}
		entry := openPrice
		type lotState struct {
			id, account, parent  string
			qty, dep, ai, ab, tv decimal.Decimal
			fx                   decimal.Decimal
			ruleVersion, ccy     string
			transferCount        int
			realized             decimal.Decimal
			lastAccrual          time.Time
			opened               time.Time
		}
		lots := map[string]*lotState{
			origin: {id: origin, account: openAccount, qty: openQty, dep: openDeposit, opened: openedAt,
				fx: dec(rep.fx), ruleVersion: rep.ruleVersion, ccy: rep.ccy},
		}
		lotByAccount := func(account string) *lotState {
			for _, lot := range lots {
				if lot.account == account && lot.qty.IsPositive() {
					return lot
				}
			}
			return nil
		}
		type accountLotTotals struct {
			qty, dep, ai, ab, tv decimal.Decimal
		}
		totalsByAccount := func(account string) accountLotTotals {
			t := accountLotTotals{}
			for _, lot := range lots {
				if lot.account != account || !lot.qty.IsPositive() {
					continue
				}
				t.qty = t.qty.Add(lot.qty)
				t.dep = t.dep.Add(lot.dep)
				t.ai = t.ai.Add(lot.ai)
				t.ab = t.ab.Add(lot.ab)
				t.tv = t.tv.Add(lot.tv)
			}
			return t
		}
		correctBy := map[string]decimal.Decimal{}
		recordedBy := map[string]decimal.Decimal{}
		type flowEval struct {
			before, after decimal.Decimal
			cashTotal     decimal.Decimal
		}
		evals := map[string]map[string]flowEval{}
		type boundaryEval struct {
			eventID, account string
			before, after    decimal.Decimal
			cashTotal        decimal.Decimal
			marginValid      bool
		}
		boundaries := []boundaryEval{}
		equityAt := func(qty, dep, ai, ab, price, fx decimal.Decimal) decimal.Decimal {
			if !qty.IsPositive() {
				return decimal.Zero
			}
			pnl := price.Sub(entry).Mul(qty).Mul(fx)
			if rep.side == "SHORT" {
				pnl = entry.Sub(price).Mul(qty).Mul(fx)
			}
			return dep.Add(pnl).Sub(ai).Sub(ab)
		}
		for _, e := range events {
			switch e.kind {
			case "SPLIT":
				for account, q := range parts {
					parts[account] = q.Mul(e.ratio)
				}
				for _, lot := range lots {
					lot.qty = lot.qty.Mul(e.ratio)
				}
				entry = entry.Div(e.ratio)
			case "COLLATERAL":
				deposits[e.account] = deposits[e.account].Add(e.amount)
				if transferCountBy[e.account] > 0 {
					transferredBy[e.account] = transferredBy[e.account].Add(e.amount)
				}
				lot := lots[e.lotID]
				if lot == nil {
					lot = lotByAccount(e.account)
				}
				if lot != nil {
					lot.dep = lot.dep.Add(e.amount)
					if lot.transferCount > 0 {
						lot.tv = lot.tv.Add(e.amount)
					}
				}
			case "ACCRUAL":
				lot := lots[e.lotID]
				if lot == nil {
					lot = lotByAccount(e.account)
				}
				canonI, canonB := e.interest, e.borrow
				if lot != nil && lot.qty.IsPositive() && !lot.fx.IsPositive() {
					lot.fx = decimal.NewFromInt(1)
				}
				if lot != nil && lot.qty.IsPositive() && (lot.ruleVersion != "" || lot.ccy != "") {
					last := lot.lastAccrual
					if last.IsZero() {
						last = lot.opened
					}
					days := int(e.at.UTC().Truncate(24*time.Hour).Sub(last.UTC().Truncate(24*time.Hour)).Hours() / 24)
					if days > 0 {
						profile := s.profileForRuleVersion(ctx, tx, lot.ruleVersion)
						terms := profile.ByMarket(rules.Market(marketOfCurrency(lot.ccy))).Margin
						rate := terms.BuyInterestAnnual
						short := rep.side == "SHORT"
						if short {
							rate = terms.BorrowFeeAnnual
						}
						notional := lot.qty.Mul(entry).Mul(lot.fx)
						canon := notional.Mul(rate).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(int64(days)))
						canonI, canonB = decimal.Zero, decimal.Zero
						if short {
							canonB = canon
						} else {
							canonI = canon
						}
						var priorI, priorB decimal.Decimal
						rrows, rerr := tx.QueryContext(ctx, `SELECT interest_delta_jpy,borrow_delta_jpy FROM margin_accrual_restatements
							WHERE event_id=? AND origin_position_id=? AND account_id=?`, e.eventID, origin, e.account)
						if rerr != nil {
							return n, rerr
						}
						for rrows.Next() {
							var iv, bv string
							if err := rrows.Scan(&iv, &bv); err != nil {
								rrows.Close()
								return n, err
							}
							priorI = priorI.Add(dec(iv))
							priorB = priorB.Add(dec(bv))
						}
						rrows.Close()
						incI := canonI.Sub(e.interest).Sub(priorI)
						incB := canonB.Sub(e.borrow).Sub(priorB)
						if !incI.IsZero() || !incB.IsZero() {
							if _, err := tx.ExecContext(ctx, `INSERT INTO margin_accrual_restatements(action_id,event_id,origin_position_id,account_id,interest_delta_jpy,borrow_delta_jpy,applied_at)
								VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_id,event_id,origin_position_id,account_id) DO UPDATE SET
								interest_delta_jpy=excluded.interest_delta_jpy, borrow_delta_jpy=excluded.borrow_delta_jpy, applied_at=excluded.applied_at`,
								a.ID, e.eventID, origin, e.account, incI.String(), incB.String(), fmtTime(s.now())); err != nil {
								return n, err
							}
						}
					} else {
						canonI, canonB = decimal.Zero, decimal.Zero
					}
				}
				interestBy[e.account] = interestBy[e.account].Add(canonI)
				borrowBy[e.account] = borrowBy[e.account].Add(canonB)
				if e.at.After(lastAccrualBy[e.account]) {
					lastAccrualBy[e.account] = e.at
				}
				if lot != nil {
					lot.ai = lot.ai.Add(canonI)
					lot.ab = lot.ab.Add(canonB)
					if e.at.After(lot.lastAccrual) {
						lot.lastAccrual = e.at
					}
				}
			case "TRANSFER":
				aggSrc := parts[e.account]
				src := aggSrc
				lot := lots[e.lotID]
				if lot == nil {
					lot = lotByAccount(e.account)
				}
				if lot != nil && lot.qty.IsPositive() {
					src = lot.qty
				}
				move := e.qty
				if move.GreaterThan(src) {
					move = src
				}
				movedDep := decimal.Zero
				movedI, movedB, movedTV := decimal.Zero, decimal.Zero, decimal.Zero
				if src.IsPositive() && move.IsPositive() {
					if lot != nil && lot.qty.IsPositive() {
						movedDep = lot.dep.Mul(move).Div(lot.qty)
						movedI = lot.ai.Mul(move).Div(lot.qty)
						movedB = lot.ab.Mul(move).Div(lot.qty)
						movedTV = lot.tv.Mul(move).Div(lot.qty)
					} else {
						movedDep = deposits[e.account].Mul(move).Div(src)
						movedI = interestBy[e.account].Mul(move).Div(src)
						movedB = borrowBy[e.account].Mul(move).Div(src)
						movedTV = transferredBy[e.account].Mul(move).Div(src)
					}
				}
				fx := e.fx
				if !fx.IsPositive() {
					fx = decimal.NewFromInt(1)
				}
				if e.price.IsPositive() && e.ref != "" {
					srcTotals := totalsByAccount(e.account)
					dstTotals := totalsByAccount(e.other)
					srcBefore := equityAt(srcTotals.qty, srcTotals.dep, srcTotals.ai, srcTotals.ab, e.price, fx)
					dstBefore := equityAt(dstTotals.qty, dstTotals.dep, dstTotals.ai, dstTotals.ab, e.price, fx)
					srcAfter := equityAt(srcTotals.qty.Sub(move), srcTotals.dep.Sub(movedDep), srcTotals.ai.Sub(movedI),
						srcTotals.ab.Sub(movedB), e.price, fx)
					dstAfter := equityAt(dstTotals.qty.Add(move), dstTotals.dep.Add(movedDep), dstTotals.ai.Add(movedI),
						dstTotals.ab.Add(movedB), e.price, fx)
					if evals[e.ref] == nil {
						evals[e.ref] = map[string]flowEval{}
					}
					srcCash := correctBy[e.account].Sub(recordedBy[e.account])
					dstCash := correctBy[e.other].Sub(recordedBy[e.other])
					sv, ok := evals[e.ref][e.account]
					if !ok {
						sv = flowEval{before: srcBefore, cashTotal: srcCash}
					}
					sv.after = srcAfter
					evals[e.ref][e.account] = sv
					dv, ok := evals[e.ref][e.other]
					if !ok {
						dv = flowEval{before: dstBefore, cashTotal: dstCash}
					}
					dv.after = dstAfter
					evals[e.ref][e.other] = dv
				}
				canonicalBasis := movedTV
				if e.price.IsPositive() {
					pnl := e.price.Sub(entry).Mul(move).Mul(fx)
					if rep.side == "SHORT" {
						pnl = entry.Sub(e.price).Mul(move).Mul(fx)
					}
					canonicalBasis = movedDep.Add(pnl).Sub(movedI).Sub(movedB).Round(0)
				} else if e.hasValue {
					canonicalBasis = e.value
				}
				destTV := canonicalBasis
				if e.hasValue {
					delta := canonicalBasis.Sub(e.value)
					if e.ref != "" {
						if flowEventBy[e.ref] == nil {
							flowEventBy[e.ref] = map[string]decimal.Decimal{}
						}
						flowEventBy[e.ref][e.other] = flowEventBy[e.ref][e.other].Add(delta)
						flowEventBy[e.ref][e.account] = flowEventBy[e.ref][e.account].Sub(delta)
					}
				}
				if lot != nil {
					if e.newLotID != "" {
						dst := lots[e.newLotID]
						if dst == nil {
							dst = &lotState{id: e.newLotID, account: e.other, parent: lot.id, opened: lot.opened, lastAccrual: lot.lastAccrual,
								fx: lot.fx, ruleVersion: lot.ruleVersion, ccy: lot.ccy}
							lots[e.newLotID] = dst
						}
						dst.qty = dst.qty.Add(move)
						dst.dep = dst.dep.Add(movedDep)
						dst.ai = dst.ai.Add(movedI)
						dst.ab = dst.ab.Add(movedB)
						dst.tv = dst.tv.Add(destTV)
						dst.transferCount = lot.transferCount + 1
						lot.qty = lot.qty.Sub(move)
						lot.dep = lot.dep.Sub(movedDep)
						lot.ai = lot.ai.Sub(movedI)
						lot.ab = lot.ab.Sub(movedB)
						lot.tv = lot.tv.Sub(movedTV)
					} else if move.Equal(src) || move.Equal(lot.qty) {
						lot.account = e.other
						lot.transferCount++
						lot.tv = destTV
					} else {
						// The operation was full at its recorded pre-split unit,
						// but canonical replay leaves a residual lot in source.
						// Keep the existing row/lot as the destination and give
						// the residual a deterministic lot key.
						residualID := fmt.Sprintf("%s:residual:%d", lot.id, e.seq)
						if e.seq == 0 {
							residualID = fmt.Sprintf("%s:residual:%s", lot.id, e.ref)
						}
						residual := &lotState{id: residualID, account: e.account, parent: lot.id, opened: lot.opened,
							qty: lot.qty.Sub(move), dep: lot.dep.Sub(movedDep), ai: lot.ai.Sub(movedI),
							ab: lot.ab.Sub(movedB), tv: lot.tv.Sub(movedTV), transferCount: lot.transferCount,
							lastAccrual: lot.lastAccrual, fx: lot.fx, ruleVersion: lot.ruleVersion, ccy: lot.ccy}
						lots[residualID] = residual
						lot.account = e.other
						lot.qty = move
						lot.dep = movedDep
						lot.ai = movedI
						lot.ab = movedB
						lot.transferCount++
						lot.tv = destTV
					}
				}
				parts[e.account] = aggSrc.Sub(move)
				deposits[e.account] = deposits[e.account].Sub(movedDep)
				interestBy[e.account] = interestBy[e.account].Sub(movedI)
				borrowBy[e.account] = borrowBy[e.account].Sub(movedB)
				transferredBy[e.account] = transferredBy[e.account].Sub(movedTV)
				parts[e.other] = parts[e.other].Add(move)
				deposits[e.other] = deposits[e.other].Add(movedDep)
				interestBy[e.other] = interestBy[e.other].Add(movedI)
				borrowBy[e.other] = borrowBy[e.other].Add(movedB)
				transferredBy[e.other] = transferredBy[e.other].Add(destTV)
				transferCountBy[e.other]++
			case "BOUNDARY":
				marginBefore, marginAfter := decimal.Zero, decimal.Zero
				marginValid := true
				bt := totalsByAccount(e.account)
				if bt.qty.IsPositive() {
					if !e.price.IsPositive() {
						marginValid = false
					} else {
						marginBefore = equityAt(bt.qty, bt.dep, bt.ai, bt.ab, e.price, e.fx)
						marginAfter = marginBefore
					}
				}
				boundaries = append(boundaries, boundaryEval{eventID: e.eventID, account: e.account,
					before: marginBefore, after: marginAfter, marginValid: marginValid,
					cashTotal: correctBy[e.account].Sub(recordedBy[e.account])})
			case "CLOSE":
				account := e.account
				lot := lots[e.lotID]
				if lot != nil && lot.account != "" {
					account = lot.account
				}
				if lot == nil {
					lot = lotByAccount(account)
				}
				if !parts[account].IsPositive() && lot == nil {
					for a, q := range parts {
						if q.IsPositive() {
							account = a
							break
						}
					}
				}
				q := e.qty
				baseQty := parts[account]
				if lot != nil && lot.qty.IsPositive() {
					baseQty = lot.qty
				}
				if q.GreaterThan(baseQty) {
					q = baseQty
				}
				release := decimal.Zero
				releaseI, releaseB, releaseTV := decimal.Zero, decimal.Zero, decimal.Zero
				if q.IsPositive() {
					if lot != nil && lot.qty.IsPositive() {
						release = lot.dep.Mul(q).Div(lot.qty)
						releaseI = lot.ai.Mul(q).Div(lot.qty)
						releaseB = lot.ab.Mul(q).Div(lot.qty)
						releaseTV = lot.tv.Mul(q).Div(lot.qty)
						lot.qty = lot.qty.Sub(q)
						lot.dep = lot.dep.Sub(release)
						lot.ai = lot.ai.Sub(releaseI)
						lot.ab = lot.ab.Sub(releaseB)
						lot.tv = lot.tv.Sub(releaseTV)
					} else if parts[account].IsPositive() {
						release = deposits[account].Mul(q).Div(parts[account])
						releaseI = interestBy[account].Mul(q).Div(parts[account])
						releaseB = borrowBy[account].Mul(q).Div(parts[account])
						releaseTV = transferredBy[account].Mul(q).Div(parts[account])
					}
					if lot != nil && lot.qty.IsZero() {
						lot.account = account
					}
					deposits[account] = deposits[account].Sub(release)
					interestBy[account] = interestBy[account].Sub(releaseI)
					borrowBy[account] = borrowBy[account].Sub(releaseB)
					transferredBy[account] = transferredBy[account].Sub(releaseTV)
					parts[account] = parts[account].Sub(q)
				}
				fx := e.fx
				if !fx.IsPositive() {
					fx = decimal.NewFromInt(1)
				}
				pnl := decimal.Zero
				if rep.side == "SHORT" {
					pnl = entry.Sub(e.price).Mul(q).Mul(fx)
				} else {
					pnl = e.price.Sub(entry).Mul(q).Mul(fx)
				}
				realizedBy[account] = realizedBy[account].Add(pnl)
				if lot != nil {
					lot.realized = lot.realized.Add(pnl)
				}
				correctBy[account] = correctBy[account].Add(release).Add(pnl).Sub(releaseI).Sub(releaseB).Sub(e.fee)
				recordedBy[account] = recordedBy[account].Add(e.cash)
			}
		}
		affected := map[string]bool{}
		for ref, byAccount := range evals {
			for account, v := range byAccount {
				eventID, err := s.transferFlowEventIDTx(ctx, tx, account, ref)
				if err != nil {
					return n, err
				}
				if eventID == "" {
					continue
				}
				ok, err := s.recordFlowBoundaryTx(ctx, tx, a.ID, origin, eventID, account, v.before, v.after, v.cashTotal, true)
				if err != nil {
					return n, err
				}
				if ok {
					affected[account] = true
				}
			}
		}
		for _, b := range boundaries {
			ok, err := s.recordFlowBoundaryTx(ctx, tx, a.ID, origin, b.eventID, b.account, b.before, b.after, b.cashTotal, b.marginValid)
			if err != nil {
				return n, err
			}
			if ok {
				affected[b.account] = true
			}
		}
		// Project each economic lot independently. Different lots never merge,
		// and only the selected lot's successor/CLOSED audit rows are touched.
		rowsByLot := map[string][]lrow{}
		for _, p := range ls {
			lotID := p.lotID
			if lotID == "" {
				lotID = p.id
			}
			rowsByLot[lotID] = append(rowsByLot[lotID], p)
		}
		for _, p := range ls {
			if p.status != "OPEN" {
				continue
			}
			if _, ok := lots[p.lotID]; ok {
				continue
			}
			lotID := p.lotID
			if lotID == "" {
				lotID = p.id
			}
			lots[lotID] = &lotState{id: lotID, account: p.account, parent: p.parentLotID,
				qty: dec(p.qty), dep: dec(p.deposit), ai: dec(p.ai), ab: dec(p.ab), tv: dec(p.tv),
				transferCount: p.transferCount, opened: parseTime(p.opened), fx: dec(p.fx), ruleVersion: p.ruleVersion, ccy: p.ccy}
		}
		for _, lot := range lots {
			rows := rowsByLot[lot.id]
			qty := lot.qty
			if qty.IsNegative() {
				qty = decimal.Zero
			}
			realized := lot.realized
			openIdx, closedIdx := -1, -1
			for i, p := range rows {
				if p.status == "OPEN" && openIdx < 0 {
					openIdx = i
				}
				if p.status == "CLOSED" {
					closedIdx = i
				}
			}
			for i, p := range rows {
				if p.status == "CLOSED" {
					r := decimal.Zero
					if i == closedIdx {
						r = realized
					}
					_, _ = tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',realized_pnl_jpy=? WHERE id=?`, decs(r), p.id)
				}
			}
			var lastParam any
			if !lot.lastAccrual.IsZero() {
				lastParam = lot.lastAccrual.UTC().Format(time.RFC3339Nano)
			}
			if qty.IsPositive() {
				realizedOpen := realized
				if closedIdx >= 0 {
					realizedOpen = decimal.Zero
				}
				if openIdx >= 0 {
					keep := rows[openIdx].id
					_, err = tx.ExecContext(ctx, `UPDATE margin_positions SET account_id=?,quantity=?,entry_price=?,deposit_jpy=?,
						accrued_interest_jpy=?,accrued_borrow_jpy=?,transferred_value_jpy=?,transfer_count=?,realized_pnl_jpy=?,
						interest_last_accrued_at=?,lot_id=?,parent_lot_id=?,status='OPEN' WHERE id=?`,
						lot.account, decs(qty), decs(entry), decs(lot.dep), decs(lot.ai), decs(lot.ab), decs(lot.tv), lot.transferCount,
						decs(realizedOpen), lastParam, lot.id, lot.parent, keep)
					if err != nil {
						return n, err
					}
					for i, p := range rows {
						if p.status == "OPEN" && i != openIdx {
							_, _ = tx.ExecContext(ctx, `UPDATE orders SET margin_position_id=? WHERE margin_position_id=?`, keep, p.id)
							_, _ = tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',transferred_value_jpy='0',status='CLOSED',realized_pnl_jpy='0' WHERE id=?`, p.id)
						}
					}
				} else {
					sourceID := rep.id
					if len(rows) > 0 {
						sourceID = rows[0].id
					}
					sid := NewID("mgn")
					_, err = tx.ExecContext(ctx, `INSERT INTO margin_positions(id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
						accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,rule_profile,rule_version,origin_position_id,lot_id,parent_lot_id,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at,interest_last_accrued_at)
						SELECT ?,?,instrument_id,symbol,name,market,currency,side,?,?,fx_rate_open,?,?,?,?,?,?,'OPEN',rule_profile,rule_version,
						COALESCE(NULLIF(origin_position_id,''),id),?,?,open_order_id,open_fill_id,lineage_state,opened_at,original_opened_at,? FROM margin_positions WHERE id=?`,
						sid, lot.account, decs(qty), decs(entry), decs(lot.dep), decs(lot.ai), decs(lot.ab), decs(realizedOpen), decs(lot.tv), lot.transferCount,
						lot.id, lot.parent, lastParam, sourceID)
					if err != nil {
						return n, err
					}
				}
			} else if openIdx >= 0 {
				_, _ = tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',transferred_value_jpy='0',status='CLOSED',realized_pnl_jpy=?,lot_id=?,parent_lot_id=? WHERE id=?`,
					decs(realized), lot.id, lot.parent, rows[openIdx].id)
				for i, p := range rows {
					if p.status == "OPEN" && i != openIdx {
						_, _ = tx.ExecContext(ctx, `UPDATE orders SET margin_position_id=? WHERE margin_position_id=?`, rows[openIdx].id, p.id)
						_, _ = tx.ExecContext(ctx, `UPDATE margin_positions SET quantity='0',deposit_jpy='0',accrued_interest_jpy='0',accrued_borrow_jpy='0',transferred_value_jpy='0',status='CLOSED',realized_pnl_jpy='0' WHERE id=?`, p.id)
					}
				}
			}
		}
		totalAdjust := decimal.Zero
		accountsCash := map[string]bool{}
		for account := range correctBy {
			accountsCash[account] = true
		}
		for account := range recordedBy {
			accountsCash[account] = true
		}
		for account := range accountsCash {
			var prior string
			_ = tx.QueryRowContext(ctx, `SELECT cash_delta_jpy FROM corporate_action_account_restatements WHERE action_id=? AND origin_position_id=? AND account_id=?`,
				a.ID, origin, account).Scan(&prior)
			// Prior corrections from earlier actions for this account, summed
			// as decimal strings (never REAL) to avoid large-value drift.
			priorAll := decimal.Zero
			prows, perr := tx.QueryContext(ctx, `SELECT cash_delta_jpy FROM corporate_action_account_restatements WHERE origin_position_id=? AND account_id=?`, origin, account)
			if perr == nil {
				for prows.Next() {
					var v string
					if err := prows.Scan(&v); err != nil {
						prows.Close()
						return n, err
					}
					priorAll = priorAll.Add(dec(v))
				}
				prows.Close()
			}
			adjust := correctBy[account].Sub(recordedBy[account]).Sub(priorAll).Round(0)
			if !adjust.IsZero() {
				if err := s.addCashTx(ctx, tx, account, money.JPY, adjust, "CORPORATE_ACTION_RESTATE", a.ID); err != nil {
					return n, err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO corporate_action_account_restatements(action_id,origin_position_id,account_id,cash_delta_jpy,applied_at)
				VALUES(?,?,?,?,?)`, a.ID, origin, account, decs(adjust), fmtTime(s.now())); err != nil {
				return n, err
			}
			totalAdjust = totalAdjust.Add(adjust)
		}
		for ref, byAccount := range flowEventBy {
			for account, target := range byAccount {
				applied := decimal.Zero
				arows, err := tx.QueryContext(ctx, `SELECT delta_jpy FROM corporate_action_transfer_event_adjustments
					WHERE origin_position_id=? AND transfer_id=? AND account_id=?`, origin, ref, account)
				if err != nil {
					return n, err
				}
				for arows.Next() {
					var v string
					if err := arows.Scan(&v); err != nil {
						arows.Close()
						return n, err
					}
					applied = applied.Add(dec(v))
				}
				arows.Close()
				delta := target.Sub(applied).Round(0)
				if delta.IsZero() {
					continue
				}
				kind := "TRANSFER_IN"
				if delta.IsNegative() {
					kind = "TRANSFER_OUT"
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,amount_jpy,instrument_id,quantity,ref_type,ref_id,memo,created_at)
					VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("led"), account, kind, money.JPY, delta.String(), delta.String(),
					a.InstrumentID, "0", "corporate_action", a.ID, "transfer basis restatement", fmtTime(s.now())); err != nil {
					return n, err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO corporate_action_transfer_event_adjustments(action_id,origin_position_id,transfer_id,account_id,delta_jpy,applied_at)
					VALUES(?,?,?,?,?,?)`, a.ID, origin, ref, account, delta.String(), fmtTime(s.now())); err != nil {
					return n, err
				}
				eventID, err := s.transferFlowEventIDTx(ctx, tx, account, ref)
				if err != nil {
					return n, err
				}
				if eventID != "" {
					var factCount int
					if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_flow_margin_facts WHERE event_id=? AND account_id=?`,
						eventID, account).Scan(&factCount); err != nil {
						return n, err
					}
					if factCount == 0 {
						// Legacy flow without immutable margin facts: retain the
						// old flow-delta correction as an after-boundary fact.
						if _, err := tx.ExecContext(ctx, `INSERT INTO performance_flow_adjustments(action_id,origin_position_id,event_id,account_id,before_delta_jpy,after_delta_jpy,applied_at)
							VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_id,origin_position_id,event_id,account_id) DO UPDATE SET
							after_delta_jpy=excluded.after_delta_jpy, applied_at=excluded.applied_at`,
							a.ID, origin, eventID, account, "0", delta.String(), fmtTime(s.now())); err != nil {
							return n, err
						}
						affected[account] = true
					}
				}
			}
		}
		for account := range affected {
			if err := s.rebuildPerformanceTx(ctx, tx, account); err != nil {
				return n, err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO corporate_action_lineage_applications(action_id,origin_position_id,cash_delta_jpy,quantity,entry_price,deposit_jpy,realized_pnl_jpy,applied_at)
			VALUES(?,?,?,?,?,?,?,?)`, a.ID, origin, decs(totalAdjust), decs(parts[rep.account]), decs(entry), decs(deposits[rep.account]), decs(realizedBy[rep.account]), fmtTime(s.now())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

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
		var bv, av string
		if err := rows.Scan(&bv, &av); err != nil {
			rows.Close()
			return false, err
		}
		priorBefore = priorBefore.Add(dec(bv))
		priorAfter = priorAfter.Add(dec(av))
	}
	rows.Close()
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
	var factBefore, factAfter, cashBaked string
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
