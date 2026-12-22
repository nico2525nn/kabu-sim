package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/shopspring/decimal"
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
	splits, err := s.splitsTx(ctx, tx, instrumentID)
	if err != nil {
		return nil, err
	}
	events := []replayEvent{}
	for _, sp := range splits {
		if !sp.at.After(s.now()) {
			events = append(events, replayEvent{at: sp.at, prio: 0, kind: "SPLIT", ratio: sp.ratio})
		}
	}

	rows, err := tx.QueryContext(ctx, `SELECT m.account_id,m.kind,m.quantity,m.price,m.created_at,m.operation_seq,
		COALESCE((SELECT f.fee_native FROM fills f WHERE f.order_id=m.ref_id AND f.instrument_id=m.instrument_id ORDER BY f.filled_at LIMIT 1),'0')
		FROM holding_movements m WHERE m.instrument_id=? AND m.kind IN ('BUY','SELL')`, instrumentID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var account, kind string
		var qty, price, fee decColumn
		var created timeColumn
		var seq int64
		if err := rows.Scan(&account, &kind, &qty, &price, &created, &seq, &fee); err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, replayEvent{at: parseTime(created), prio: 2, seq: seq, kind: kind, account: account,
			qty: dec(qty), price: dec(price), fee: dec(fee)})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	rows, err = tx.QueryContext(ctx, `SELECT t.from_account_id,t.to_account_id,ti.quantity,ti.detail_json,t.created_at,t.operation_seq
		FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
		WHERE ti.kind='SPOT' AND ti.instrument_id=? AND t.status='COMPLETED'`, instrumentID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var from, to, detail string
		var qty decColumn
		var created timeColumn
		var seq int64
		if err := rows.Scan(&from, &to, &qty, &detail, &created, &seq); err != nil {
			rows.Close()
			return nil, err
		}
		var meta struct {
			ValueJPY decColumn `json:"valueJpy"`
		}
		if err := json.Unmarshal([]byte(detail), &meta); err != nil {
			rows.Close()
			return nil, fmt.Errorf("transfer detail: %w", err)
		}
		events = append(events, replayEvent{at: parseTime(created), prio: 3, seq: seq, kind: "TRANSFER", account: from, other: to,
			qty: dec(qty), value: dec(meta.ValueJPY)})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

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

// spotSplitFactorTx multiplies the split ratios that had taken effect by at.
func (s *Store) spotSplitFactorTx(ctx context.Context, tx *sql.Tx, instrumentID string, at time.Time, appliedOnly bool) (decimal.Decimal, error) {
	splits, err := s.splitsTx(ctx, tx, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	factor := decimal.NewFromInt(1)
	for _, sp := range splits {
		if !sp.at.After(at) && (sp.applied || !appliedOnly) {
			factor = factor.Mul(sp.ratio)
		}
	}
	return factor, nil
}

// spotQtyAtSeqTx reconstructs the canonical spot quantity at a recorded flow
// boundary. movementSeq freezes the movement rows that existed at that flow, so
// a later sale/buy cannot leak into an earlier boundary.
func (s *Store) spotQtyAtSeqTx(ctx context.Context, tx *sql.Tx, instrumentID, accountID string, at time.Time, movementSeq int64) (decimal.Decimal, error) {
	splits, err := s.splitsTx(ctx, tx, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	events := []replayEvent{}
	for _, sp := range splits {
		if !sp.at.After(at) {
			events = append(events, replayEvent{at: sp.at, prio: 0, kind: "SPLIT", ratio: sp.ratio})
		}
	}
	mrows, err := tx.QueryContext(ctx, `SELECT account_id,kind,quantity,created_at FROM holding_movements
		WHERE instrument_id=? AND rowid<=? AND kind IN ('BUY','SELL','TRANSFER_IN','TRANSFER_OUT')`, instrumentID, movementSeq)
	if err != nil {
		return decimal.Zero, err
	}
	for mrows.Next() {
		var account, kind string
		var qty decColumn
		var created timeColumn
		if err := mrows.Scan(&account, &kind, &qty, &created); err != nil {
			mrows.Close()
			return decimal.Zero, err
		}
		events = append(events, replayEvent{at: parseTime(created), prio: 2, kind: kind, account: account, qty: dec(qty)})
	}
	if err := closeRows(mrows); err != nil {
		return decimal.Zero, err
	}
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

// reconcileSpotSplitTx sets current spot holdings to the temporal replay
// result. Existing holdings for an instrument with no replayable history are
// left untouched (unavailable), never guessed or blanket-multiplied.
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
	if err := closeRows(rows); err != nil {
		return 0, err
	}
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
	if err := closeRows(hrows); err != nil {
		return 0, err
	}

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
		eventID, account, kind, ref      string
		before, after, price, fx, factor decColumn
		at                               timeColumn
		movementSeq                      int64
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
	if err := closeRows(frows); err != nil {
		return 0, err
	}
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
				var from, to string
				var qty decColumn
				if err := trows.Scan(&from, &to, &qty); err != nil {
					trows.Close()
					return n, err
				}
				if from == b.account || to == b.account {
					move = move.Add(dec(qty))
					match = true
				}
			}
			if err := closeRows(trows); err != nil {
				return 0, err
			}
			if match {
				// The transfer direction is resolved by the row's account:
				// source reduces, destination increases by the actual units,
				// never by the split factor applied to the transferred units.
				var from, to string
				if err := tx.QueryRowContext(ctx, `SELECT from_account_id,to_account_id FROM transfers WHERE id=?`, b.ref).Scan(&from, &to); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return n, err
				}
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

// openingMarginTx returns the original opening quantity, price and deposit
// for a position lineage. Exact fill/order links are used first; legacy rows
// require a unique match within the same account and timestamps, otherwise the
// lineage is explicitly unavailable rather than borrowing another account.
func (s *Store) openingMarginTx(ctx context.Context, tx *sql.Tx, positionID, instrumentID, side, opened, account string) (decimal.Decimal, decimal.Decimal, decimal.Decimal, string, error) {
	unavailable := func(err error) (decimal.Decimal, decimal.Decimal, decimal.Decimal, string, error) {
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return decimal.Zero, decimal.Zero, decimal.Zero, "", err
	}
	var openFillID string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(open_fill_id,'') FROM margin_positions WHERE id=?`, positionID).Scan(&openFillID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return unavailable(err)
	}
	var orderID string
	var fee, qty, price decColumn
	if openFillID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT account_id,order_id,quantity,price,fee_jpy FROM fills WHERE id=?`, openFillID).Scan(&account, &orderID, &qty, &price, &fee); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return unavailable(err)
			}
			openFillID = ""
		}
	}
	if openFillID == "" {
		fillSide := "BUY"
		if side == "SHORT" {
			fillSide = "SELL"
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM fills WHERE account_id=? AND instrument_id=? AND product='MARGIN' AND effect='OPEN' AND side=? AND filled_at=?`,
			account, instrumentID, fillSide, opened).Scan(&count); err != nil {
			return unavailable(err)
		}
		if count != 1 {
			return unavailable(nil)
		}
		if err := tx.QueryRowContext(ctx, `SELECT account_id,order_id,quantity,price,fee_jpy FROM fills WHERE account_id=? AND instrument_id=? AND product='MARGIN' AND effect='OPEN' AND side=? AND filled_at=?`,
			account, instrumentID, fillSide, opened).Scan(&account, &orderID, &qty, &price, &fee); err != nil {
			return unavailable(err)
		}
	}
	deposit := decimal.Zero
	var amount decColumn
	if err := tx.QueryRowContext(ctx, `SELECT amount FROM ledger_entries WHERE kind='MARGIN_OPEN' AND ref_id=? ORDER BY created_at LIMIT 1`, orderID).Scan(&amount); err == nil {
		deposit = dec(amount).Neg().Sub(dec(fee))
	} else if !errors.Is(err, sql.ErrNoRows) {
		return unavailable(err)
	}
	if deposit.IsNegative() {
		deposit = decimal.Zero
	}
	return dec(qty), dec(price), deposit, account, nil
}
