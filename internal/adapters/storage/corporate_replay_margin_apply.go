package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/rules"
)

func (r *marginReplay) apply(ctx context.Context, e marginEvent) error {
	switch e.kind {
	case eventSplit:
		r.applySplit(e)
	case eventClose:
		r.applyClose(e)
	case eventTransfer:
		r.applyTransfer(e)
	case eventBoundary:
		r.applyBoundary(e)
	case eventAccrual:
		return r.applyAccrual(ctx, e)
	case eventCollateral:
		r.applyCollateral(e)
	}
	return nil
}

func (r *marginReplay) applySplit(e marginEvent) {
	for _, a := range r.accounts {
		a.qty = a.qty.Mul(e.ratio)
	}
	for _, lot := range r.lots {
		lot.qty = lot.qty.Mul(e.ratio)
	}
	r.entry = r.entry.Div(e.ratio)
}

func (r *marginReplay) applyCollateral(e marginEvent) {
	add := func(b *marginBasis, moved bool) {
		b.deposit = b.deposit.Add(e.amount)
		if moved {
			b.transferred = b.transferred.Add(e.amount)
		}
	}
	a := r.account(e.account)
	add(&a.basis, a.transferCount > 0)
	if lot := r.lot(e.lotID, e.account); lot != nil {
		add(&lot.basis, lot.transferCount > 0)
	}
}

// applyAccrual charges the financing cost of the replayed lot. The recorded
// charge was computed from the unsplit position and is restated.
func (r *marginReplay) applyAccrual(ctx context.Context, e marginEvent) error {
	lot := r.lot(e.lotID, e.account)
	interest, borrow := e.interest, e.borrow
	if lot != nil && lot.qty.IsPositive() {
		lot.fx = orOne(lot.fx)
		if lot.ruleVersion != "" || lot.ccy != "" {
			interest, borrow = decimal.Zero, decimal.Zero
			// A second charge on the same day costs nothing more.
			if days := lot.daysSinceAccrual(e.at); days > 0 {
				var err error
				if interest, borrow, err = r.financingCost(ctx, lot, days); err != nil {
					return err
				}
				if err := r.restateAccrual(ctx, e, interest, borrow); err != nil {
					return err
				}
			}
		}
	}
	charge := marginBasis{interest: interest, borrow: borrow}
	a := r.account(e.account)
	a.basis = a.basis.add(charge)
	if lot != nil {
		lot.basis = lot.basis.add(charge)
		if e.at.After(lot.lastAccrual) {
			lot.lastAccrual = e.at
		}
	}
	return nil
}

// daysSinceAccrual counts the calendar days since the lot was last charged.
func (lot *lotReplay) daysSinceAccrual(at time.Time) int64 {
	last := lot.lastAccrual
	if last.IsZero() {
		last = lot.opened
	}
	const day = 24 * time.Hour
	return int64(at.UTC().Truncate(day).Sub(last.UTC().Truncate(day)) / day)
}

func (r *marginReplay) financingCost(ctx context.Context, lot *lotReplay, days int64) (interest, borrow decimal.Decimal, err error) {
	profile, err := r.s.profileForRuleVersion(ctx, r.tx, lot.ruleVersion)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	terms := profile.ByMarket(rules.Market(marketOfCurrency(lot.ccy))).Margin
	cost := func(annual decimal.Decimal) decimal.Decimal {
		return lot.qty.Mul(r.entry).Mul(lot.fx).Mul(annual).Div(decimal.NewFromInt(int64(terms.InterestDayCount))).Mul(decimal.NewFromInt(days))
	}
	if r.short() {
		return decimal.Zero, cost(terms.BorrowFeeAnnual), nil
	}
	return cost(terms.BuyInterestAnnual), decimal.Zero, nil
}

func (r *marginReplay) restateAccrual(ctx context.Context, e marginEvent, interest, borrow decimal.Decimal) error {
	interest, borrow = interest.Sub(e.interest), borrow.Sub(e.borrow)
	err := forEachRow(ctx, r.tx, func(rows *sql.Rows) error {
		var i, b decColumn
		err := rows.Scan(&i, &b)
		interest, borrow = interest.Sub(dec(i)), borrow.Sub(dec(b))
		return err
	}, `SELECT interest_delta_jpy,borrow_delta_jpy FROM margin_accrual_restatements WHERE event_id=? AND origin_position_id=? AND account_id=?`,
		e.eventID, r.origin, e.account)
	if err != nil || (interest.IsZero() && borrow.IsZero()) {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO margin_accrual_restatements(action_id,event_id,origin_position_id,account_id,interest_delta_jpy,borrow_delta_jpy,applied_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_id,event_id,origin_position_id,account_id) DO UPDATE SET
		interest_delta_jpy=excluded.interest_delta_jpy, borrow_delta_jpy=excluded.borrow_delta_jpy, applied_at=excluded.applied_at`,
		r.action.ID, e.eventID, r.origin, e.account, interest.String(), borrow.String(), fmtTime(r.s.now()))
	return err
}

func (r *marginReplay) applyBoundary(e marginEvent) {
	b := boundaryValue{eventID: e.eventID, account: e.account, priced: true}
	b.cash = r.account(e.account).cashCorrection()
	if qty, basis := r.openTotals(e.account); qty.IsPositive() {
		b.priced = e.price.IsPositive()
		if b.priced {
			b.before = r.equity(qty, basis, e.price, e.fx)
			b.after = b.before
		}
	}
	r.boundaries = append(r.boundaries, b)
}

func (r *marginReplay) applyTransfer(e marginEvent) {
	from, to := r.account(e.account), r.account(e.other)
	lot := r.lot(e.lotID, e.account)
	available, basis := from.qty, from.basis
	if lot != nil && lot.qty.IsPositive() {
		available, basis = lot.qty, lot.basis
	}
	move := decimal.Min(e.qty, available)
	moved := marginBasis{}
	if available.IsPositive() && move.IsPositive() {
		moved = basis.share(move, available)
	}
	fx := orOne(e.fx)
	if e.price.IsPositive() {
		r.noteTransferValue(e, move, moved, fx)
	}
	// What the receiving account takes the position over for.
	arrived := moved
	if e.price.IsPositive() {
		arrived.transferred = r.equity(move, moved, e.price, fx).Round(0)
	} else if e.hasRecordedValue {
		arrived.transferred = e.recordedValue
	}
	if e.hasRecordedValue {
		if r.transferDeltas[e.ref] == nil {
			r.transferDeltas[e.ref] = map[string]decimal.Decimal{}
		}
		deltas, delta := r.transferDeltas[e.ref], arrived.transferred.Sub(e.recordedValue)
		deltas[e.other] = deltas[e.other].Add(delta)
		deltas[e.account] = deltas[e.account].Sub(delta)
	}
	if lot != nil {
		r.moveLot(e, lot, move, move.Equal(available) || move.Equal(lot.qty), moved, arrived)
	}
	from.qty, from.basis = from.qty.Sub(move), from.basis.sub(moved)
	to.qty, to.basis = to.qty.Add(move), to.basis.add(arrived)
	to.transferCount++
}

// noteTransferValue keeps the margin equity of both accounts before the first
// and after the last item of a transfer.
func (r *marginReplay) noteTransferValue(e marginEvent, move decimal.Decimal, moved marginBasis, fx decimal.Decimal) {
	if r.transferValues[e.ref] == nil {
		r.transferValues[e.ref] = map[string]*flowValue{}
	}
	note := func(account string, change func(decimal.Decimal, marginBasis) (decimal.Decimal, marginBasis)) {
		qty, basis := r.openTotals(account)
		v := r.transferValues[e.ref][account]
		if v == nil {
			v = &flowValue{before: r.equity(qty, basis, e.price, fx), cash: r.account(account).cashCorrection()}
			r.transferValues[e.ref][account] = v
		}
		qty, basis = change(qty, basis)
		v.after = r.equity(qty, basis, e.price, fx)
	}
	note(e.account, func(q decimal.Decimal, b marginBasis) (decimal.Decimal, marginBasis) {
		return q.Sub(move), b.sub(moved)
	})
	note(e.other, func(q decimal.Decimal, b marginBasis) (decimal.Decimal, marginBasis) {
		return q.Add(move), b.add(moved)
	})
}

func (r *marginReplay) moveLot(e marginEvent, lot *lotReplay, move decimal.Decimal, whole bool, moved, arrived marginBasis) {
	switch {
	case e.newLotID != "":
		dst := r.lots[e.newLotID]
		if dst == nil {
			dst = &lotReplay{id: e.newLotID, account: e.other, parent: lot.id, opened: lot.opened, lastAccrual: lot.lastAccrual,
				fx: lot.fx, ruleVersion: lot.ruleVersion, ccy: lot.ccy}
			r.lots[e.newLotID] = dst
		}
		dst.qty, dst.basis = dst.qty.Add(move), dst.basis.add(arrived)
		dst.transferCount = lot.transferCount + 1
		lot.qty, lot.basis = lot.qty.Sub(move), lot.basis.sub(moved)
	case whole:
		lot.account = e.other
		lot.transferCount++
		lot.basis.transferred = arrived.transferred
	default:
		// The operation was full at its recorded pre-split unit, but the replay
		// leaves a residual lot in the source. Keep the existing row/lot as the
		// destination and give the residual a deterministic lot key.
		residual := *lot
		residual.id = fmt.Sprintf("%s:residual:%d", lot.id, e.seq)
		if e.seq == 0 {
			residual.id = fmt.Sprintf("%s:residual:%s", lot.id, e.ref)
		}
		residual.account, residual.parent, residual.realized = e.account, lot.id, decimal.Zero
		residual.qty, residual.basis = lot.qty.Sub(move), lot.basis.sub(moved)
		r.lots[residual.id] = &residual
		lot.account, lot.qty, lot.basis = e.other, move, arrived
		lot.transferCount++
	}
}

func (r *marginReplay) applyClose(e marginEvent) {
	account := e.account
	lot := r.lots[e.lotID]
	if lot != nil {
		account = lot.account
	} else if lot = r.lot("", account); lot == nil && !r.account(account).qty.IsPositive() {
		// The position had moved on; the close belongs to whoever holds it.
		for _, id := range sortedKeys(r.accounts) {
			if r.accounts[id].qty.IsPositive() {
				account = id
				break
			}
		}
	}
	a := r.account(account)
	available, basis := a.qty, a.basis
	byLot := lot != nil && lot.qty.IsPositive()
	if byLot {
		available, basis = lot.qty, lot.basis
	}
	qty := decimal.Min(e.qty, available)
	released := marginBasis{}
	if qty.IsPositive() {
		released = basis.share(qty, available)
		if byLot {
			lot.qty, lot.basis = lot.qty.Sub(qty), lot.basis.sub(released)
		}
		a.qty, a.basis = a.qty.Sub(qty), a.basis.sub(released)
	}
	pnl := r.pnl(e.price, qty, orOne(e.fx))
	a.realized = a.realized.Add(pnl)
	if lot != nil {
		lot.realized = lot.realized.Add(pnl)
	}
	a.closed = true
	a.correctCash = a.correctCash.Add(released.deposit).Add(pnl).Sub(released.interest).Sub(released.borrow).Sub(e.fee)
	a.recordedCash = a.recordedCash.Add(e.cash)
}
