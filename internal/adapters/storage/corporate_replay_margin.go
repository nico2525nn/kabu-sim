package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
)

// A split can arrive after margin positions were already closed, moved between
// accounts or charged interest. Each lineage (one opening and everything that
// came from it) is then replayed from its opening with every split in place:
//
//	load      the rows and the recorded events, in the order they happened
//	apply     each event to the replayed lots and accounts
//	project   the lots back onto margin_positions
//	restate   cash, transfer values and performance by the difference

// reconcileMarginLineagesTx replays every lineage of the instrument that was
// opened before the split and returns how many it changed.
func (s *Store) reconcileMarginLineagesTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	effective, err := s.actionEffectiveStart(ctx, tx, a)
	if err != nil {
		return 0, err
	}
	origins := []string{}
	err = forEachRow(ctx, tx, func(rows *sql.Rows) error {
		var id string
		err := rows.Scan(&id)
		origins = append(origins, id)
		return err
	}, `SELECT DISTINCT COALESCE(NULLIF(origin_position_id,''),id) FROM margin_positions
		WHERE instrument_id=? AND original_opened_at<?`, a.InstrumentID, fmtCutoff(effective))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, origin := range origins {
		done, err := s.replayMarginLineageTx(ctx, tx, a, origin)
		if err != nil {
			return n, err
		}
		if done {
			n++
		}
	}
	return n, nil
}

func (s *Store) replayMarginLineageTx(ctx context.Context, tx *sql.Tx, a CorporateAction, origin string) (bool, error) {
	var applied int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM corporate_action_lineage_applications WHERE action_id=? AND origin_position_id=?`, a.ID, origin).Scan(&applied); err != nil {
		return false, err
	}
	if applied > 0 {
		return false, nil
	}
	r := &marginReplay{s: s, tx: tx, action: a, origin: origin, lotOf: map[string]string{}, affected: map[string]bool{},
		accounts: map[string]*accountReplay{}, lots: map[string]*lotReplay{},
		transferValues: map[string]map[string]*flowValue{}, transferDeltas: map[string]map[string]decimal.Decimal{}}
	if err := r.loadRows(ctx); err != nil || len(r.rows) == 0 {
		return false, err
	}
	if ok, err := r.openLot(ctx); err != nil || !ok {
		return false, err
	}
	events, err := r.loadEvents(ctx)
	if err != nil {
		return false, err
	}
	for _, e := range events {
		if err := r.apply(ctx, e); err != nil {
			return false, err
		}
	}
	if err := r.recordFlowValues(ctx); err != nil {
		return false, err
	}
	if err := r.projectLots(ctx); err != nil {
		return false, err
	}
	cash, err := r.restateCash(ctx)
	if err != nil {
		return false, err
	}
	if err := r.restateTransfers(ctx); err != nil {
		return false, err
	}
	for _, account := range sortedKeys(r.affected) {
		if err := s.rebuildPerformanceTx(ctx, tx, account); err != nil {
			return false, err
		}
	}
	first := r.account(r.rows[0].account)
	_, err = tx.ExecContext(ctx, `INSERT INTO corporate_action_lineage_applications(action_id,origin_position_id,cash_delta_jpy,quantity,entry_price,deposit_jpy,realized_pnl_jpy,applied_at)
		VALUES(?,?,?,?,?,?,?,?)`, a.ID, origin, decs(cash), decs(first.qty), decs(r.entry), decs(first.basis.deposit), decs(first.realized), fmtTime(s.now()))
	return err == nil, err
}

type marginReplay struct {
	s      *Store
	tx     *sql.Tx
	action CorporateAction
	origin string

	rows  []lineageRow      // every position row of the lineage, oldest first
	lotOf map[string]string // position row id -> lot id

	entry    decimal.Decimal // per share, in current share units
	accounts map[string]*accountReplay
	lots     map[string]*lotReplay

	transferValues map[string]map[string]*flowValue      // transfer -> account
	transferDeltas map[string]map[string]decimal.Decimal // transfer -> account
	boundaries     []boundaryValue
	affected       map[string]bool // accounts whose performance changed
}

type lineageRow struct {
	id, account, side, status, lotID, parentLotID, ccy, ruleVersion string
	qty, deposit, interest, borrow, transferred, fx                 decColumn
	opened                                                          timeColumn
	transferCount                                                   int
}

// marginBasis is the part of a position that follows its shares pro rata.
type marginBasis struct {
	deposit, interest, borrow, transferred decimal.Decimal
}

func (b marginBasis) add(o marginBasis) marginBasis {
	return marginBasis{b.deposit.Add(o.deposit), b.interest.Add(o.interest), b.borrow.Add(o.borrow), b.transferred.Add(o.transferred)}
}

func (b marginBasis) sub(o marginBasis) marginBasis {
	return marginBasis{b.deposit.Sub(o.deposit), b.interest.Sub(o.interest), b.borrow.Sub(o.borrow), b.transferred.Sub(o.transferred)}
}

func (b marginBasis) share(part, whole decimal.Decimal) marginBasis {
	of := func(v decimal.Decimal) decimal.Decimal { return v.Mul(part).Div(whole) }
	return marginBasis{of(b.deposit), of(b.interest), of(b.borrow), of(b.transferred)}
}

type lotReplay struct {
	id, account, parent string
	qty                 decimal.Decimal
	basis               marginBasis
	fx                  decimal.Decimal
	ruleVersion, ccy    string
	transferCount       int
	realized            decimal.Decimal
	opened, lastAccrual time.Time
}

// accountReplay is what one account holds of the lineage across its lots.
type accountReplay struct {
	qty           decimal.Decimal
	basis         marginBasis
	realized      decimal.Decimal
	transferCount int
	// Cash the closes should have paid, and the cash they did pay.
	closed                    bool
	correctCash, recordedCash decimal.Decimal
}

func (a *accountReplay) cashCorrection() decimal.Decimal { return a.correctCash.Sub(a.recordedCash) }

// flowValue is an account's margin equity on both sides of a money flow, and
// the cash correction already due when it happened.
type flowValue struct{ before, after, cash decimal.Decimal }

type boundaryValue struct {
	flowValue
	eventID, account string
	priced           bool
}

type marginEventKind int

const (
	eventSplit marginEventKind = iota
	eventClose
	eventTransfer
	eventBoundary
	eventAccrual
	eventCollateral
)

// marginEventOrder decides between events that carry the same time and no sequence.
var marginEventOrder = map[marginEventKind]int{eventSplit: 0, eventTransfer: 1, eventAccrual: 1, eventClose: 2, eventBoundary: 2, eventCollateral: 3}

type marginEvent struct {
	kind           marginEventKind
	at             time.Time
	seq            int64
	account, other string // other receives a transfer
	lotID          string
	newLotID       string // the lot a partial transfer created
	ref            string // transfer id
	eventID        string // accrual or performance flow event

	ratio, qty, price, fx decimal.Decimal
	fee, cash, amount     decimal.Decimal
	interest, borrow      decimal.Decimal
	recordedValue         decimal.Decimal
	hasRecordedValue      bool
}

func (r *marginReplay) account(id string) *accountReplay {
	a := r.accounts[id]
	if a == nil {
		a = &accountReplay{}
		r.accounts[id] = a
	}
	return a
}

// lot finds the lot an event names. Old events name none; they mean the
// account's open lot.
func (r *marginReplay) lot(id, account string) *lotReplay {
	if lot := r.lots[id]; lot != nil {
		return lot
	}
	for _, key := range sortedKeys(r.lots) {
		if lot := r.lots[key]; lot.account == account && lot.qty.IsPositive() {
			return lot
		}
	}
	return nil
}

func (r *marginReplay) short() bool { return r.rows[0].side == "SHORT" }

func (r *marginReplay) pnl(price, qty, fx decimal.Decimal) decimal.Decimal {
	d := price.Sub(r.entry)
	if r.short() {
		d = d.Neg()
	}
	return d.Mul(qty).Mul(fx)
}

func (r *marginReplay) equity(qty decimal.Decimal, b marginBasis, price, fx decimal.Decimal) decimal.Decimal {
	if !qty.IsPositive() {
		return decimal.Zero
	}
	return b.deposit.Add(r.pnl(price, qty, fx)).Sub(b.interest).Sub(b.borrow)
}

// openTotals sums the open lots of an account.
func (r *marginReplay) openTotals(account string) (decimal.Decimal, marginBasis) {
	qty, basis := decimal.Zero, marginBasis{}
	for _, lot := range r.lots {
		if lot.account == account && lot.qty.IsPositive() {
			qty, basis = qty.Add(lot.qty), basis.add(lot.basis)
		}
	}
	return qty, basis
}

func orOne(d decimal.Decimal) decimal.Decimal {
	if d.IsPositive() {
		return d
	}
	return decimal.NewFromInt(1)
}
