package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type TransferCash struct {
	Currency money.Currency `json:"currency"`
	Amount   string         `json:"amount"`
}

type TransferSpot struct {
	InstrumentID string `json:"instrumentId"`
	Quantity     string `json:"quantity"`
}

type TransferMargin struct {
	PositionID string `json:"positionId"`
	Quantity   string `json:"quantity"`
}

type TransferInput struct {
	UserID        string           `json:"-"`
	FromAccountID string           `json:"fromAccountId"`
	ToAccountID   string           `json:"toAccountId"`
	Cash          []TransferCash   `json:"cash"`
	Spot          []TransferSpot   `json:"spot"`
	Margin        []TransferMargin `json:"margin"`
	Note          string           `json:"note"`
}

type TransferResult struct {
	ID            string           `json:"id"`
	FromAccountID string           `json:"fromAccountId"`
	ToAccountID   string           `json:"toAccountId"`
	Status        string           `json:"status"`
	ValueJPY      string           `json:"valueJpy"`
	Items         []map[string]any `json:"items"`
	CreatedAt     string           `json:"createdAt"`
}

type IdemCommand struct{ Key, Hash, Method, Path string }

// Transfer moves cash, spot holdings and margin positions between two accounts
// owned by the same user in one transaction. Related open close orders and
// reservations move with a full asset. Partial transfers are rejected while
// related orders exist; this is the documented split-avoidance policy.
func (s *Store) Transfer(ctx context.Context, in TransferInput) (TransferResult, error) {
	return s.transfer(ctx, in, nil)
}

func (s *Store) TransferWithKey(ctx context.Context, in TransferInput, meta IdemCommand) (TransferResult, error) {
	return s.transfer(ctx, in, &meta)
}

func (s *Store) transfer(ctx context.Context, in TransferInput, meta *IdemCommand) (TransferResult, error) {
	if in.FromAccountID == in.ToAccountID {
		return TransferResult{}, Err("VALIDATION", "移行元と移行先が同じです", 400)
	}
	if len(in.Cash) == 0 && len(in.Spot) == 0 && len(in.Margin) == 0 {
		return TransferResult{}, Err("VALIDATION", "移行する資産がありません", 400)
	}
	var result TransferResult
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			rec, found, err := s.IdempotencyTx(ctx, tx, in.UserID, meta.Key)
			if err != nil {
				return err
			}
			if found && rec.RequestHash != meta.Hash {
				return Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)
			}
			if found {
				return unmarshalJSON(rec.ResponseBody, &result)
			}
		}
		t := &transferTx{s: s, tx: tx, in: in, id: NewID("trf"), at: s.now()}
		var err error
		if result, err = t.run(ctx); err != nil || meta == nil {
			return err
		}
		return s.SaveIdempotencyTx(ctx, tx, in.UserID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, mustJSON(result))
	})
	if err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

// transferTx is one transfer inside its transaction.
type transferTx struct {
	s  *Store
	tx *sql.Tx
	in TransferInput
	id string
	at time.Time

	totalJPY decimal.Decimal
	items    []map[string]any // as returned to the client
}

func (t *transferTx) run(ctx context.Context) (TransferResult, error) {
	none := TransferResult{}
	if err := t.checkOwner(ctx); err != nil {
		return none, err
	}
	accounts := []string{t.in.FromAccountID, t.in.ToAccountID}
	for _, account := range accounts {
		if _, err := t.s.accrueMarginAccountAsOfTx(ctx, t.tx, account, t.at); err != nil {
			return none, err
		}
	}
	before := make([]flowState, len(accounts))
	for i, account := range accounts {
		var err error
		if before[i], err = t.s.flowStateTx(ctx, t.tx, account); err != nil {
			return none, err
		}
	}
	seq, err := t.s.NextAuditSeqTx(ctx, t.tx)
	if err != nil {
		return none, err
	}
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO transfers(id,user_id,from_account_id,to_account_id,status,note,operation_seq,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		t.id, t.in.UserID, t.in.FromAccountID, t.in.ToAccountID, "COMPLETED", truncate(t.in.Note, 300), seq, fmtTime(t.at)); err != nil {
		return none, err
	}
	for _, c := range t.in.Cash {
		if err := t.moveCash(ctx, c); err != nil {
			return none, err
		}
	}
	for _, spot := range t.in.Spot {
		if err := t.moveSpot(ctx, spot); err != nil {
			return none, err
		}
	}
	for _, margin := range t.in.Margin {
		if err := t.moveMargin(ctx, margin); err != nil {
			return none, err
		}
	}
	if len(t.in.Margin) > 0 {
		if err := t.moveMarginCall(ctx); err != nil {
			return none, err
		}
	}
	after := make([]flowState, len(accounts))
	for i, account := range accounts {
		if after[i], err = t.s.flowStateTx(ctx, t.tx, account); err != nil {
			return none, err
		}
	}
	for i, flow := range []decimal.Decimal{t.totalJPY.Neg(), t.totalJPY} {
		if err := t.s.applyFlowTxRefFacts(ctx, t.tx, accounts[i], before[i].equity, flow, after[i].equity, "TRANSFER", t.id,
			mergeMarginFlowFacts(before[i].margin, after[i].margin), mergeSpotFlowFacts(before[i].spot, after[i].spot)); err != nil {
			return none, err
		}
	}
	for _, account := range accounts {
		if err := t.s.BumpAccountVersion(ctx, t.tx, account); err != nil {
			return none, err
		}
	}
	return TransferResult{ID: t.id, FromAccountID: t.in.FromAccountID, ToAccountID: t.in.ToAccountID, Status: "COMPLETED",
		ValueJPY: t.totalJPY.Round(0).StringFixed(0), Items: t.items, CreatedAt: fmtTime(t.at)}, nil
}

func (t *transferTx) checkOwner(ctx context.Context) error {
	for _, a := range []struct{ id, missing string }{
		{t.in.FromAccountID, "移行元口座が見つかりません"}, {t.in.ToAccountID, "移行先口座が見つかりません"},
	} {
		if _, err := t.s.AccountOwnedTx(ctx, t.tx, t.in.UserID, a.id); err != nil {
			return NotFoundAs(err, Err("ACCOUNT_NOT_FOUND", a.missing, 404))
		}
	}
	return nil
}

func (t *transferTx) moveCash(ctx context.Context, c TransferCash) error {
	amount, err := money.ParseNumber(c.Amount)
	if err != nil || !c.Currency.Valid() || !amount.IsPositive() {
		return Err("VALIDATION", "現金移行の金額が不正です", 400)
	}
	available, err := t.s.AvailableCashTx(ctx, t.tx, t.in.FromAccountID, c.Currency)
	if err != nil {
		return err
	}
	if amount.GreaterThan(available) {
		return Err("INSUFFICIENT_CASH", "移行可能な現金が不足しています", 409)
	}
	if err := t.s.addCashTx(ctx, t.tx, t.in.FromAccountID, c.Currency, amount.Neg(), "TRANSFER_OUT", t.id); err != nil {
		return err
	}
	if err := t.s.addCashTx(ctx, t.tx, t.in.ToAccountID, c.Currency, amount, "TRANSFER_IN", t.id); err != nil {
		return err
	}
	rate, err := t.rate(ctx, c.Currency)
	if err != nil {
		return err
	}
	value := amount.Mul(rate)
	t.totalJPY = t.totalJPY.Add(value)
	t.items = append(t.items, map[string]any{"kind": "CASH", "currency": c.Currency, "amount": amount.String(), "valueJpy": value.Round(0).StringFixed(0)})
	return t.addItem(ctx, "CASH", "", string(c.Currency), amount, decimal.Zero, "", map[string]any{"valueJpy": value.Round(0).String()})
}

func (t *transferTx) moveSpot(ctx context.Context, sp TransferSpot) error {
	instr, err := t.s.InstrumentTx(ctx, t.tx, sp.InstrumentID)
	if err != nil {
		return NotFoundAs(err, Err("INSTRUMENT_NOT_FOUND", "銘柄が見つかりません", 404))
	}
	qty, err := money.ParseNumber(sp.Quantity)
	if err != nil || !qty.IsPositive() {
		return Err("VALIDATION", "株数が不正です", 400)
	}
	lot, err := t.s.spotLotTx(ctx, t.tx, t.in.FromAccountID, instr.ID)
	if err != nil {
		return NotFoundAs(err, Err("NO_POSITION", "移行する保有がありません", 409))
	}
	if qty.GreaterThan(lot.qty) {
		return Err("INSUFFICIENT_QUANTITY", "移行する株数が保有を超えています", 409)
	}
	related, err := t.s.relatedSpotSellOrdersTx(ctx, t.tx, t.in.FromAccountID, instr.ID)
	if err != nil {
		return err
	}
	if !qty.Equal(lot.qty) && len(related) > 0 {
		return Err("TRANSFER_ORDER_CONFLICT", "未約定の売却注文があるため、全株数を移行してください（または注文を取消してください）", 409)
	}
	q, rate, err := t.price(ctx, instr.ID, instr.Currency)
	if err != nil {
		return err
	}
	value := qty.Mul(q.Price.Mul(rate)).Round(0)
	t.totalJPY = t.totalJPY.Add(value)
	t.items = append(t.items, map[string]any{"kind": "SPOT", "instrumentId": instr.ID, "quantity": qty.String(), "valueJpy": value.StringFixed(0), "price": q.Price.String()})
	if err := t.addItem(ctx, "SPOT", instr.ID, "", decimal.Zero, qty, "",
		map[string]any{"valueJpy": value.StringFixed(0), "price": q.Price.String(), "priceTime": fmtTime(q.MarketTime)}); err != nil {
		return err
	}
	if err := t.moveLot(ctx, instr, lot, qty, value); err != nil {
		return err
	}
	if err := t.moveOrders(ctx, related); err != nil {
		return err
	}
	return t.addLedger(ctx, instr.ID, qty, value)
}

func (t *transferTx) moveMargin(ctx context.Context, mp TransferMargin) error {
	missing := Err("POSITION_NOT_FOUND", "移行する信用建玉が見つかりません", 404)
	p, err := t.s.MarginPositionTx(ctx, t.tx, mp.PositionID)
	if err != nil {
		return NotFoundAs(err, missing)
	}
	if p.AccountID != t.in.FromAccountID || p.Status != "OPEN" {
		return missing
	}
	qty, err := money.ParseNumber(mp.Quantity)
	if err != nil || !qty.IsPositive() {
		return Err("VALIDATION", "建玉数量が不正です", 400)
	}
	if qty.GreaterThan(p.Quantity) {
		return Err("INSUFFICIENT_QUANTITY", "建玉数量を超えています", 409)
	}
	related, err := t.s.relatedMarginOrdersTx(ctx, t.tx, t.in.FromAccountID, p.ID)
	if err != nil {
		return err
	}
	full := qty.Equal(p.Quantity)
	if !full && len(related) > 0 {
		return Err("TRANSFER_ORDER_CONFLICT", "未約定の返済注文があるため、建玉全体を移行してください", 409)
	}
	q, rate, err := t.price(ctx, p.InstrumentID, p.Currency)
	if err != nil {
		return err
	}
	share := p.Share(qty)
	value := share.EquityJPY(p.PNL(q.Price, qty).Mul(rate))
	detail := map[string]any{
		"valueJpy": value.StringFixed(0), "entryPrice": p.EntryPrice.String(), "openedAt": fmtTime(p.OriginalOpenedAt),
		"price": q.Price.String(), "fxRate": rate.String(), "depositShare": share.DepositJPY.String(), "side": p.Side,
	}
	if full {
		if _, err := t.tx.ExecContext(ctx, `UPDATE margin_positions SET account_id=?,transferred_value_jpy=?,transfer_count=transfer_count+1 WHERE id=?`,
			t.in.ToAccountID, value.String(), p.ID); err != nil {
			return err
		}
		if err := t.moveOrders(ctx, related); err != nil {
			return err
		}
	} else {
		created, err := t.splitMargin(ctx, p, qty, share, value)
		if err != nil {
			return err
		}
		// The split replay finds the destination position by this.
		detail["newPositionId"] = created
	}
	t.totalJPY = t.totalJPY.Add(value)
	t.items = append(t.items, map[string]any{"kind": "MARGIN", "positionId": p.ID, "instrumentId": p.InstrumentID, "quantity": qty.String(), "valueJpy": value.StringFixed(0), "side": p.Side})
	if err := t.addItem(ctx, "MARGIN", p.InstrumentID, string(p.Currency), decimal.Zero, qty, p.ID, detail); err != nil {
		return err
	}
	return t.addLedger(ctx, p.InstrumentID, qty, value)
}

// splitMargin moves part of a position into a new one at the destination. It
// keeps the entry, dates, accrued costs and lineage, and returns the new id.
func (t *transferTx) splitMargin(ctx context.Context, p MarginPosition, qty decimal.Decimal, share MarginShare, value decimal.Decimal) (string, error) {
	created := p
	created.ID, created.AccountID, created.Quantity = NewID("mgn"), t.in.ToAccountID, qty
	created.DepositJPY, created.AccruedInterestJPY, created.AccruedBorrowJPY = share.DepositJPY, share.InterestJPY, share.BorrowJPY
	created.TransferredValueJPY, created.TransferCount, created.RealizedPNLJPY = value, p.TransferCount+1, decimal.Zero
	if err := t.s.CreateMarginPositionTx(ctx, t.tx, &created, p.RuleProfile, p.RuleVersion); err != nil {
		return "", err
	}
	if _, err := t.tx.ExecContext(ctx, `UPDATE margin_positions SET lot_id=id,
		(origin_position_id,parent_lot_id,open_order_id,open_fill_id,lineage_state,interest_last_accrued_at)=
		(SELECT COALESCE(NULLIF(p.origin_position_id,''),p.id),COALESCE(NULLIF(p.lot_id,''),p.id),COALESCE(p.open_order_id,''),
			COALESCE(p.open_fill_id,''),p.lineage_state,p.interest_last_accrued_at FROM margin_positions p WHERE p.id=?)
		WHERE id=?`, p.ID, created.ID); err != nil {
		return "", err
	}
	p.Quantity = p.Quantity.Sub(qty)
	p.DepositJPY = p.DepositJPY.Sub(share.DepositJPY)
	p.AccruedInterestJPY = p.AccruedInterestJPY.Sub(share.InterestJPY)
	p.AccruedBorrowJPY = p.AccruedBorrowJPY.Sub(share.BorrowJPY)
	p.TransferredValueJPY = p.TransferredValueJPY.Sub(share.TransferredJPY)
	return created.ID, t.s.UpdateMarginPositionTx(ctx, t.tx, p)
}

// moveMarginCall lets the call deadline follow the positions. A destination
// with an earlier call keeps it, and so does a source with positions left.
func (t *transferTx) moveMarginCall(ctx context.Context) error {
	var deadline sql.NullString
	var reason, market string
	err := t.tx.QueryRowContext(ctx, `SELECT call_deadline,call_reason,call_market FROM margin_states WHERE account_id=?`, t.in.FromAccountID).Scan(&deadline, &reason, &market)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !deadline.Valid {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO margin_states(account_id,call_status,call_deadline,call_reason,call_market,negative_equity_jpy,updated_at)
		VALUES(?,'CALL',?,?,?,'0',?)
		ON CONFLICT(account_id) DO UPDATE SET call_status='CALL',call_deadline=excluded.call_deadline,
		call_reason=excluded.call_reason,call_market=excluded.call_market,updated_at=excluded.updated_at
		WHERE margin_states.call_deadline IS NULL OR excluded.call_deadline<margin_states.call_deadline`,
		t.in.ToAccountID, deadline.String, reason+" (transferred)", market, fmtTime(t.at)); err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE margin_states SET call_status='NONE',call_deadline=NULL,call_reason='',call_market='',updated_at=?
		WHERE account_id=? AND NOT EXISTS(SELECT 1 FROM margin_positions p WHERE p.account_id=margin_states.account_id AND p.status='OPEN')`,
		fmtTime(t.at), t.in.FromAccountID)
	return err
}

// rate is the yen value of one unit of the currency.
func (t *transferTx) rate(ctx context.Context, currency money.Currency) (decimal.Decimal, error) {
	if currency != money.USD {
		return decimal.NewFromInt(1), nil
	}
	return t.s.FXRateTx(ctx, t.tx)
}

func (t *transferTx) price(ctx context.Context, instrumentID string, currency money.Currency) (Quote, decimal.Decimal, error) {
	q, err := t.s.QuoteTx(ctx, t.tx, instrumentID)
	if err != nil {
		return Quote{}, decimal.Zero, NotFoundAs(err, Err("QUOTE_UNAVAILABLE", "移行評価に必要な株価がありません", 503))
	}
	rate, err := t.rate(ctx, currency)
	return q, rate, err
}

// moveOrders takes the open closing orders and their reservations along.
func (t *transferTx) moveOrders(ctx context.Context, orders []Order) error {
	for _, o := range orders {
		if _, err := t.tx.ExecContext(ctx, `UPDATE orders SET account_id=?,updated_at=? WHERE id=?`, t.in.ToAccountID, fmtTime(t.at), o.ID); err != nil {
			return err
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE reservations SET account_id=?,updated_at=? WHERE order_id=? AND status='ACTIVE'`, t.in.ToAccountID, fmtTime(t.at), o.ID); err != nil {
			return err
		}
		if err := t.s.AddOrderEventTx(ctx, t.tx, o.ID, "TRANSFERRED", "account "+t.in.ToAccountID); err != nil {
			return err
		}
	}
	return nil
}

func (t *transferTx) addItem(ctx context.Context, kind, instrumentID, currency string, amount, quantity decimal.Decimal, marginID string, detail map[string]any) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO transfer_items(id,transfer_id,kind,instrument_id,currency,amount,quantity,margin_position_id,detail_json)
		VALUES(?,?,?,?,?,?,?,?,?)`, NewID("tri"), t.id, kind, instrumentID, currency, amount.String(), quantity.String(), marginID, mustJSON(detail))
	return err
}

func (t *transferTx) addLedger(ctx context.Context, instrumentID string, qty, value decimal.Decimal) error {
	for _, e := range []struct {
		account, kind string
		qty, value    decimal.Decimal
	}{
		{t.in.FromAccountID, "TRANSFER_OUT", qty.Neg(), value.Neg()},
		{t.in.ToAccountID, "TRANSFER_IN", qty, value},
	} {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,instrument_id,quantity,ref_type,ref_id,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), e.account, e.kind, money.JPY, e.value.String(), instrumentID, e.qty.String(), "transfer", t.id, fmtTime(t.at)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) relatedSpotSellOrdersTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID string) ([]Order, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE account_id=? AND instrument_id=? AND status IN ('PENDING','ACTIVE') AND side='SELL' AND product='CASH'`, accountID, instrumentID)
	if err != nil {
		return nil, err
	}
	all := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, o)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	out := []Order{}
	for _, o := range all {
		if o.ParentID != "" {
			var ps string
			if err := tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=?`, o.ParentID).Scan(&ps); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if ps != "FILLED" {
				continue
			}
		}
		out = append(out, o)
	}
	return out, nil
}

func (s *Store) relatedMarginOrdersTx(ctx context.Context, tx *sql.Tx, accountID, positionID string) ([]Order, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE account_id=? AND margin_position_id=? AND status IN ('PENDING','ACTIVE')`, accountID, positionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// spotLot is one row of holdings.
type spotLot struct {
	id                                              string
	qty, avg, basis, transferredQty, transferredJPY decimal.Decimal
	opened                                          time.Time
}

func (s *Store) spotLotTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID string) (spotLot, error) {
	lot := spotLot{}
	var qty, avg, basis, transferredQty, transferredJPY decColumn
	var opened timeColumn
	err := tx.QueryRowContext(ctx, `SELECT id,quantity,avg_cost,cost_basis_native,transferred_quantity,transferred_value_jpy,opened_at
		FROM holdings WHERE account_id=? AND instrument_id=?`, accountID, instrumentID).Scan(&lot.id, &qty, &avg, &basis, &transferredQty, &transferredJPY, &opened)
	if errors.Is(err, sql.ErrNoRows) {
		return spotLot{}, ErrNotFound
	}
	lot.qty, lot.avg, lot.basis, lot.opened = dec(qty), dec(avg), dec(basis), parseTime(opened)
	lot.transferredQty, lot.transferredJPY = dec(transferredQty), dec(transferredJPY)
	return lot, err
}

// moveLot moves shares with their share of the cost basis and merges them into
// what the destination already holds.
func (t *transferTx) moveLot(ctx context.Context, instr Instrument, lot spotLot, qty, value decimal.Decimal) error {
	now := fmtTime(t.at)
	movedBasis := lot.basis
	if qty.Equal(lot.qty) {
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM holdings WHERE id=?`, lot.id); err != nil {
			return err
		}
	} else {
		movedBasis = lot.basis.Mul(qty).Div(lot.qty)
		restQty, restJPY := lot.transferredQty.Sub(lot.transferredQty.Mul(qty).Div(lot.qty)), lot.transferredJPY
		if lot.transferredQty.IsPositive() {
			restJPY = restJPY.Mul(restQty).Div(lot.transferredQty)
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,updated_at=? WHERE id=?`,
			lot.qty.Sub(qty).String(), lot.basis.Sub(movedBasis).String(), restQty.String(), restJPY.String(), now, lot.id); err != nil {
			return err
		}
	}
	dst, err := t.s.spotLotTx(ctx, t.tx, t.in.ToAccountID, instr.ID)
	switch {
	case errors.Is(err, ErrNotFound):
		dst.id = NewID("hld")
		_, err = t.tx.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`, dst.id, t.in.ToAccountID, instr.ID, instr.LocalSymbol, instr.Name, instr.Market, instr.Currency,
			qty.String(), lot.avg.String(), movedBasis.String(), value.String(), qty.String(), fmtTime(lot.opened), now)
	case err == nil:
		opened := lot.opened
		if dst.opened.Before(opened) {
			opened = dst.opened
		}
		total, basis := dst.qty.Add(qty), dst.basis.Add(movedBasis)
		_, err = t.tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,avg_cost=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,transfer_count=transfer_count+1,opened_at=?,updated_at=? WHERE id=?`,
			total.String(), basis.Div(total).String(), basis.String(), dst.transferredQty.Add(qty).String(), dst.transferredJPY.Add(value).String(), fmtTime(opened), now, dst.id)
	}
	if err != nil {
		return err
	}
	seq, err := t.s.NextAuditSeqTx(ctx, t.tx)
	if err != nil {
		return err
	}
	for _, m := range []struct {
		account, holding, kind string
		qty                    decimal.Decimal
	}{
		{t.in.FromAccountID, lot.id, "TRANSFER_OUT", qty.Neg()}, {t.in.ToAccountID, dst.id, "TRANSFER_IN", qty},
	} {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,operation_seq,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("hmv"), m.account, m.holding, instr.ID, m.kind, m.qty.String(), "0", lot.avg.String(), "transfer", t.id, seq, now); err != nil {
			return err
		}
	}
	return nil
}

// flowState is what an account was worth, and what it held, at a money flow.
type flowState struct {
	equity AccountEquity
	margin map[string]marginFlowFact
	spot   map[string]spotFlowFact
}

func (s *Store) flowStateTx(ctx context.Context, tx *sql.Tx, accountID string) (flowState, error) {
	var f flowState
	var err error
	if f.equity, err = s.EquityTx(ctx, tx, accountID); err != nil {
		return f, err
	}
	if f.margin, err = s.marginFlowFactsTx(ctx, tx, accountID); err != nil {
		return f, err
	}
	f.spot, err = s.spotFlowFactsTx(ctx, tx, accountID)
	return f, err
}

func mergeMarginFlowFacts(before, after map[string]marginFlowFact) map[string]marginFlowFact {
	out := map[string]marginFlowFact{}
	for origin, f := range before {
		out[origin] = marginFlowFact{Before: f.Before, Price: f.Price, FX: f.FX}
	}
	for origin, f := range after {
		v := out[origin]
		v.After = f.After
		if !f.Price.IsZero() {
			v.Price, v.FX = f.Price, f.FX
		}
		out[origin] = v
	}
	return out
}

func mergeSpotFlowFacts(before, after map[string]spotFlowFact) map[string]spotFlowFact {
	out := map[string]spotFlowFact{}
	for instrument, f := range before {
		out[instrument] = spotFlowFact{BeforeQty: f.BeforeQty, Price: f.Price, FX: f.FX, SplitFactor: f.SplitFactor, MovementSeq: f.MovementSeq}
	}
	for instrument, f := range after {
		v := out[instrument]
		v.AfterQty = f.AfterQty
		if !f.Price.IsZero() {
			v.Price, v.FX, v.SplitFactor, v.MovementSeq = f.Price, f.FX, f.SplitFactor, f.MovementSeq
		}
		out[instrument] = v
	}
	return out
}
