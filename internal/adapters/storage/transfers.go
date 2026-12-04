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

type transferValue struct {
	totalJPY decimal.Decimal
	items    []map[string]any
}

// Transfer moves cash, spot holdings and margin positions between two accounts
// owned by the same user in one transaction. Related open close orders and
// reservations move with a full asset. Partial transfers are rejected while
// related orders exist; this is the documented split-avoidance policy.
type IdemCommand struct{ Key, Hash, Method, Path string }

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
	now := s.now()
	id := NewID("trf")
	result := TransferResult{ID: id, FromAccountID: in.FromAccountID, ToAccountID: in.ToAccountID, Status: "COMPLETED", CreatedAt: fmtTime(now)}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			if rec, ok, err := s.IdempotencyTx(ctx, tx, in.UserID, meta.Key); err != nil {
				return err
			} else if ok {
				if rec.RequestHash != meta.Hash {
					return Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)
				}
				if err := unmarshalJSON(rec.ResponseBody, &result); err != nil {
					return err
				}
				return nil
			}
		}
		var fromUser, toUser string
		if err := tx.QueryRowContext(ctx, `SELECT user_id FROM accounts WHERE id=?`, in.FromAccountID).Scan(&fromUser); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Err("ACCOUNT_NOT_FOUND", "移行元口座が見つかりません", 404)
			}
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT user_id FROM accounts WHERE id=?`, in.ToAccountID).Scan(&toUser); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Err("ACCOUNT_NOT_FOUND", "移行先口座が見つかりません", 404)
			}
			return err
		}
		if fromUser != in.UserID || toUser != in.UserID {
			return ErrNotFound
		}
		if _, err := s.accrueMarginAccountAsOfTx(ctx, tx, in.FromAccountID, now); err != nil {
			return err
		}
		if _, err := s.accrueMarginAccountAsOfTx(ctx, tx, in.ToAccountID, now); err != nil {
			return err
		}
		fromBefore, _, err := s.EquityTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toBefore, _, err := s.EquityTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		fromBeforeFacts, err := s.marginFlowFactsTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toBeforeFacts, err := s.marginFlowFactsTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		fromSpotBefore, err := s.spotFlowFactsTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toSpotBefore, err := s.spotFlowFactsTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		val := transferValue{}
		transferSeq, err := s.NextAuditSeqTx(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO transfers(id,user_id,from_account_id,to_account_id,status,note,operation_seq,created_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, in.UserID, in.FromAccountID, in.ToAccountID, "COMPLETED", truncate(in.Note, 300), transferSeq, fmtTime(now)); err != nil {
			return err
		}
		// Cash.
		for _, c := range in.Cash {
			amt := dec(c.Amount)
			if !c.Currency.Valid() || !amt.IsPositive() {
				return Err("VALIDATION", "現金移行の金額が不正です", 400)
			}
			avail, err := s.AvailableCashTx(ctx, tx, in.FromAccountID, c.Currency)
			if err != nil {
				return err
			}
			if amt.GreaterThan(avail) {
				return Err("INSUFFICIENT_CASH", "移行可能な現金が不足しています", 409)
			}
			if err := s.addCashTx(ctx, tx, in.FromAccountID, c.Currency, amt.Neg(), "TRANSFER_OUT", id); err != nil {
				return err
			}
			if err := s.addCashTx(ctx, tx, in.ToAccountID, c.Currency, amt, "TRANSFER_IN", id); err != nil {
				return err
			}
			jpy := amt
			if c.Currency == money.USD {
				fx, err := s.FXRateTx(ctx, tx)
				if err != nil {
					return err
				}
				jpy = amt.Mul(fx)
			}
			val.totalJPY = val.totalJPY.Add(jpy)
			val.items = append(val.items, map[string]any{"kind": "CASH", "currency": c.Currency, "amount": amt.String(), "valueJpy": jpy.Round(0).StringFixed(0)})
			_ = insertTransferItem(ctx, tx, id, "CASH", "", string(c.Currency), amt, decimal.Zero, "", map[string]any{"valueJpy": jpy.Round(0).String()})
		}
		// Spot holdings.
		for _, sp := range in.Spot {
			instr, err := s.InstrumentTx(ctx, tx, sp.InstrumentID)
			if err != nil {
				return Err("INSTRUMENT_NOT_FOUND", "銘柄が見つかりません", 404)
			}
			qty := dec(sp.Quantity)
			if !qty.IsPositive() {
				return Err("VALIDATION", "株数が不正です", 400)
			}
			var hid, hqty, avg, basis, tq, tv, opened string
			err = tx.QueryRowContext(ctx, `SELECT id,quantity,avg_cost,cost_basis_native,transferred_quantity,transferred_value_jpy,opened_at
				FROM holdings WHERE account_id=? AND instrument_id=?`, in.FromAccountID, sp.InstrumentID).Scan(&hid, &hqty, &avg, &basis, &tq, &tv, &opened)
			if errors.Is(err, sql.ErrNoRows) {
				return Err("NO_POSITION", "移行する保有がありません", 409)
			}
			if err != nil {
				return err
			}
			holdQty := dec(hqty)
			if qty.GreaterThan(holdQty) {
				return Err("INSUFFICIENT_QUANTITY", "移行する株数が保有を超えています", 409)
			}
			related, err := s.relatedSpotSellOrdersTx(ctx, tx, in.FromAccountID, sp.InstrumentID)
			if err != nil {
				return err
			}
			full := qty.Equal(holdQty)
			if !full && len(related) > 0 {
				return Err("TRANSFER_ORDER_CONFLICT", "未約定の売却注文があるため、全株数を移行してください（または注文を取消してください）", 409)
			}
			var q Quote
			q, err = s.quoteTx(ctx, tx, sp.InstrumentID)
			if err != nil {
				return Err("QUOTE_UNAVAILABLE", "移行評価に必要な株価がありません", 503)
			}
			priceJPY := q.Price
			if instr.Currency == money.USD {
				fx, err := s.FXRateTx(ctx, tx)
				if err != nil {
					return err
				}
				priceJPY = q.Price.Mul(fx)
			}
			value := qty.Mul(priceJPY).Round(0)
			val.totalJPY = val.totalJPY.Add(value)
			idem := map[string]any{"valueJpy": value.StringFixed(0), "price": q.Price.String(), "priceTime": fmtTime(q.MarketTime)}
			val.items = append(val.items, map[string]any{"kind": "SPOT", "instrumentId": sp.InstrumentID, "quantity": qty.String(), "valueJpy": value.StringFixed(0), "price": q.Price.String()})
			_ = insertTransferItem(ctx, tx, id, "SPOT", sp.InstrumentID, "", decimal.Zero, qty, "", idem)
			// Reserve shares and open sell orders only on full transfer.
			var movedOrders []Order
			if full {
				movedOrders = related
			}
			if err := s.moveSpotHoldingTx(ctx, tx, in, instr, hid, holdQty, qty, dec(avg), dec(basis), dec(tq), dec(tv), parseTime(opened), value, full); err != nil {
				return err
			}
			for i := range movedOrders {
				if _, err := tx.ExecContext(ctx, `UPDATE orders SET account_id=?,updated_at=? WHERE id=?`, in.ToAccountID, fmtTime(now), movedOrders[i].ID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE reservations SET account_id=?,updated_at=? WHERE order_id=? AND status='ACTIVE'`, in.ToAccountID, fmtTime(now), movedOrders[i].ID); err != nil {
					return err
				}
				_, _ = tx.ExecContext(ctx, `INSERT INTO order_events(id,order_id,kind,detail,created_at) VALUES(?,?,?,?,?)`, NewID("oev"), movedOrders[i].ID, "TRANSFERRED", "account "+in.ToAccountID, fmtTime(now))
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,instrument_id,quantity,ref_type,ref_id,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), in.FromAccountID, "TRANSFER_OUT", money.JPY, value.Neg().String(), instr.ID, qty.Neg().String(), "transfer", id, fmtTime(now)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,instrument_id,quantity,ref_type,ref_id,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), in.ToAccountID, "TRANSFER_IN", money.JPY, value.String(), instr.ID, qty.String(), "transfer", id, fmtTime(now)); err != nil {
				return err
			}
		}
		// Margin positions.
		var sourceCallDeadline, sourceCallReason, sourceCallMarket string
		var sourceCall bool
		if len(in.Margin) > 0 {
			var deadline sql.NullString
			_ = tx.QueryRowContext(ctx, `SELECT call_status,call_deadline,call_reason,call_market FROM margin_states WHERE account_id=?`, in.FromAccountID).
				Scan(new(string), &deadline, &sourceCallReason, &sourceCallMarket)
			if deadline.Valid {
				sourceCall = true
				sourceCallDeadline = deadline.String
			}
		}
		for _, mp := range in.Margin {
			p, err := s.MarginPositionTx(ctx, tx, mp.PositionID)
			if err != nil || p.AccountID != in.FromAccountID || p.Status != "OPEN" {
				return Err("POSITION_NOT_FOUND", "移行する信用建玉が見つかりません", 404)
			}
			qty := dec(mp.Quantity)
			if !qty.IsPositive() {
				return Err("VALIDATION", "建玉数量が不正です", 400)
			}
			if qty.GreaterThan(p.Quantity) {
				return Err("INSUFFICIENT_QUANTITY", "建玉数量を超えています", 409)
			}
			related, err := s.relatedMarginOrdersTx(ctx, tx, in.FromAccountID, p.ID)
			if err != nil {
				return err
			}
			full := qty.Equal(p.Quantity)
			if !full && len(related) > 0 {
				return Err("TRANSFER_ORDER_CONFLICT", "未約定の返済注文があるため、建玉全体を移行してください", 409)
			}
			q, err := s.quoteTx(ctx, tx, p.InstrumentID)
			if err != nil {
				return Err("QUOTE_UNAVAILABLE", "移行評価に必要な株価がありません", 503)
			}
			fxPos := decimal.NewFromInt(1)
			if p.Currency == money.USD {
				fxPos, err = s.FXRateTx(ctx, tx)
				if err != nil {
					return err
				}
			}
			pnl := q.Price.Sub(p.EntryPrice).Mul(qty)
			if p.Side == "SHORT" {
				pnl = p.EntryPrice.Sub(q.Price).Mul(qty)
			}
			depositShare := p.DepositJPY.Mul(qty).Div(p.Quantity)
			accruedShare := p.AccruedInterestJPY.Add(p.AccruedBorrowJPY).Mul(qty).Div(p.Quantity)
			equity := depositShare.Add(pnl.Mul(fxPos)).Sub(accruedShare).Round(0)
			val.totalJPY = val.totalJPY.Add(equity)
			val.items = append(val.items, map[string]any{"kind": "MARGIN", "positionId": p.ID, "instrumentId": p.InstrumentID, "quantity": qty.String(), "valueJpy": equity.StringFixed(0), "side": p.Side})
			_ = insertTransferItem(ctx, tx, id, "MARGIN", p.InstrumentID, string(p.Currency), decimal.Zero, qty, p.ID, map[string]any{
				"valueJpy": equity.StringFixed(0), "entryPrice": p.EntryPrice.String(), "openedAt": fmtTime(p.OriginalOpenedAt),
				"price": q.Price.String(), "fxRate": fxPos.String(), "depositShare": depositShare.String(), "side": p.Side,
			})
			if full {
				_, err := tx.ExecContext(ctx, `UPDATE margin_positions SET account_id=?,transferred_value_jpy=?,transfer_count=transfer_count+1 WHERE id=?`,
					in.ToAccountID, equity.String(), p.ID)
				if err != nil {
					return err
				}
				for i := range related {
					if _, err := tx.ExecContext(ctx, `UPDATE orders SET account_id=?,updated_at=? WHERE id=?`, in.ToAccountID, fmtTime(now), related[i].ID); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `UPDATE reservations SET account_id=?,updated_at=? WHERE order_id=? AND status='ACTIVE'`, in.ToAccountID, fmtTime(now), related[i].ID); err != nil {
						return err
					}
				}
			} else {
				// Split the position; the destination gets a new position with
				// preserved entry, dates, accrued costs and margin deadline.
				newP := p
				newP.ID = NewID("mgn")
				newP.AccountID = in.ToAccountID
				newP.Quantity = qty
				newP.DepositJPY = depositShare
				newP.AccruedInterestJPY = p.AccruedInterestJPY.Mul(qty).Div(p.Quantity)
				newP.AccruedBorrowJPY = p.AccruedBorrowJPY.Mul(qty).Div(p.Quantity)
				newP.TransferredValueJPY = equity
				newP.TransferCount = p.TransferCount + 1
				newP.RealizedPNLJPY = decimal.Zero
				newP.Status = "OPEN"
				newP.RuleProfile = p.RuleProfile
				newP.RuleVersion = p.RuleVersion
				if err := s.CreateMarginPositionTx(ctx, tx, &newP, p.RuleProfile, p.RuleVersion); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE margin_positions SET
					origin_position_id=COALESCE((SELECT NULLIF(origin_position_id,'') FROM margin_positions WHERE id=?),?),
					lot_id=?,
					parent_lot_id=(SELECT COALESCE(NULLIF(lot_id,''),id) FROM margin_positions WHERE id=?),
					open_order_id=COALESCE((SELECT open_order_id FROM margin_positions WHERE id=?),''),
					open_fill_id=COALESCE((SELECT open_fill_id FROM margin_positions WHERE id=?),''),
					lineage_state=(SELECT lineage_state FROM margin_positions WHERE id=?),
					interest_last_accrued_at=(SELECT interest_last_accrued_at FROM margin_positions WHERE id=?) WHERE id=?`,
					p.ID, p.ID, newP.ID, p.ID, p.ID, p.ID, p.ID, p.ID, newP.ID); err != nil {
					return err
				}
				// Preserve the destination identity for temporal split replay.
				if _, err := tx.ExecContext(ctx, `UPDATE transfer_items SET detail_json=json_set(detail_json,'$.newPositionId',?)
					WHERE transfer_id=? AND kind='MARGIN' AND margin_position_id=?`, newP.ID, id, p.ID); err != nil {
					return err
				}
				if p.TransferCount > 0 || !p.TransferredValueJPY.IsZero() {
					p.TransferredValueJPY = p.TransferredValueJPY.Sub(p.TransferredValueJPY.Mul(qty).Div(p.Quantity))
				}
				p.Quantity = p.Quantity.Sub(qty)
				p.DepositJPY = p.DepositJPY.Sub(depositShare)
				p.AccruedInterestJPY = p.AccruedInterestJPY.Sub(newP.AccruedInterestJPY)
				p.AccruedBorrowJPY = p.AccruedBorrowJPY.Sub(newP.AccruedBorrowJPY)
				if err := s.UpdateMarginPositionTx(ctx, tx, p); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,instrument_id,quantity,ref_type,ref_id,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), in.FromAccountID, "TRANSFER_OUT", money.JPY, equity.Neg().String(), p.InstrumentID, qty.Neg().String(), "transfer", id, fmtTime(now)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,instrument_id,quantity,ref_type,ref_id,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), in.ToAccountID, "TRANSFER_IN", money.JPY, equity.String(), p.InstrumentID, qty.String(), "transfer", id, fmtTime(now)); err != nil {
				return err
			}
		}
		if sourceCall && len(in.Margin) > 0 {
			// The account-level call deadline follows the transferred position.
			// If the destination already has an earlier call, retain the earlier
			// deadline; if the source retains open positions, it keeps its call.
			var destDeadline sql.NullString
			_ = tx.QueryRowContext(ctx, `SELECT call_deadline FROM margin_states WHERE account_id=?`, in.ToAccountID).Scan(&destDeadline)
			if !destDeadline.Valid || sourceCallDeadline < destDeadline.String {
				_, _ = tx.ExecContext(ctx, `INSERT INTO margin_states(account_id,call_status,call_deadline,call_reason,call_market,negative_equity_jpy,updated_at)
					VALUES(?, 'CALL', ?, ?, ?, '0', ?)
					ON CONFLICT(account_id) DO UPDATE SET call_status='CALL', call_deadline=excluded.call_deadline,
					call_reason=excluded.call_reason, call_market=excluded.call_market, updated_at=excluded.updated_at`,
					in.ToAccountID, sourceCallDeadline, sourceCallReason+" (transferred)", sourceCallMarket, fmtTime(now))
			}
			var remaining int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM margin_positions WHERE account_id=? AND status='OPEN'`, in.FromAccountID).Scan(&remaining)
			if remaining == 0 {
				_, _ = tx.ExecContext(ctx, `UPDATE margin_states SET call_status='NONE',call_deadline=NULL,call_reason='',call_market='',updated_at=? WHERE account_id=?`,
					fmtTime(now), in.FromAccountID)
			}
		}
		fromAfter, _, err := s.EquityTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toAfter, _, err := s.EquityTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		fromAfterFacts, err := s.marginFlowFactsTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toAfterFacts, err := s.marginFlowFactsTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		fromSpotAfter, err := s.spotFlowFactsTx(ctx, tx, in.FromAccountID)
		if err != nil {
			return err
		}
		toSpotAfter, err := s.spotFlowFactsTx(ctx, tx, in.ToAccountID)
		if err != nil {
			return err
		}
		if err := s.applyFlowTxRefFacts(ctx, tx, in.FromAccountID, fromBefore, val.totalJPY.Neg(), fromAfter,
			"TRANSFER", id, mergeMarginFlowFacts(fromBeforeFacts, fromAfterFacts), mergeSpotFlowFacts(fromSpotBefore, fromSpotAfter)); err != nil {
			return err
		}
		if err := s.applyFlowTxRefFacts(ctx, tx, in.ToAccountID, toBefore, val.totalJPY, toAfter,
			"TRANSFER", id, mergeMarginFlowFacts(toBeforeFacts, toAfterFacts), mergeSpotFlowFacts(toSpotBefore, toSpotAfter)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE transfers SET status='COMPLETED' WHERE id=?`, id); err != nil {
			return err
		}
		result.ValueJPY = val.totalJPY.Round(0).StringFixed(0)
		result.Items = val.items
		if err := s.BumpAccountVersion(ctx, tx, in.FromAccountID); err != nil {
			return err
		}
		if err := s.BumpAccountVersion(ctx, tx, in.ToAccountID); err != nil {
			return err
		}
		if meta != nil {
			return s.SaveIdempotencyTx(ctx, tx, in.UserID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, mustJSON(result))
		}
		return nil
	})
	if err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

// QuoteTx reads the authoritative quote inside an existing transaction.
func (s *Store) QuoteTx(ctx context.Context, tx *sql.Tx, instrumentID string) (Quote, error) {
	return s.quoteTx(ctx, tx, instrumentID)
}

func (s *Store) quoteTx(ctx context.Context, tx *sql.Tx, instrumentID string) (Quote, error) {
	q, err := scanQuote(tx.QueryRowContext(ctx, `SELECT `+quoteCols+` FROM quotes WHERE instrument_id=?`, instrumentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Quote{}, ErrNotFound
	}
	return q, err
}

func insertTransferItem(ctx context.Context, tx *sql.Tx, transferID, kind, instrumentID, currency string, amount, quantity decimal.Decimal, marginID string, detail map[string]any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO transfer_items(id,transfer_id,kind,instrument_id,currency,amount,quantity,margin_position_id,detail_json)
		VALUES(?,?,?,?,?,?,?,?,?)`, NewID("tri"), transferID, kind, instrumentID, currency, amount.String(), quantity.String(), marginID, mustJSON(detail))
	return err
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
	rows.Close()
	out := []Order{}
	for _, o := range all {
		if o.ParentID != "" {
			var ps string
			_ = tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=?`, o.ParentID).Scan(&ps)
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

func (s *Store) moveSpotHoldingTx(ctx context.Context, tx *sql.Tx, in TransferInput, instr Instrument, sourceHoldingID string, holdQty, moveQty, avg, basis, tq, tv decimal.Decimal, openedAt time.Time, value decimal.Decimal, full bool) error {
	now := fmtTime(s.now())
	remainingQty := holdQty.Sub(moveQty)
	sourceBasis := basis
	movedBasis := basis
	if !full {
		movedBasis = basis.Mul(moveQty).Div(holdQty)
		sourceBasis = basis.Sub(movedBasis)
	}
	remTQ, remTV := tq, tv
	if full {
		remTQ, remTV = decimal.Zero, decimal.Zero
		if _, err := tx.ExecContext(ctx, `DELETE FROM holdings WHERE id=?`, sourceHoldingID); err != nil {
			return err
		}
	} else {
		soldTQ := tq.Mul(moveQty).Div(holdQty)
		remTQ = tq.Sub(soldTQ)
		if tq.IsPositive() {
			remTV = tv.Mul(remTQ).Div(tq)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,updated_at=? WHERE id=?`,
			remainingQty.String(), sourceBasis.String(), remTQ.String(), remTV.String(), now, sourceHoldingID); err != nil {
			return err
		}
	}
	// Destination merge preserves original cost basis across both lots.
	var did string
	var dq, da, db, dtq, dtv, dopen string
	err := tx.QueryRowContext(ctx, `SELECT id,quantity,avg_cost,cost_basis_native,transferred_quantity,transferred_value_jpy,opened_at
		FROM holdings WHERE account_id=? AND instrument_id=?`, in.ToAccountID, instr.ID).Scan(&did, &dq, &da, &db, &dtq, &dtv, &dopen)
	newQty := moveQty
	newBasis := movedBasis
	newTQ := moveQty
	newTV := value
	openAt := openedAt
	if err == nil {
		newQty = dec(dq).Add(moveQty)
		newBasis = dec(db).Add(movedBasis)
		newTQ = dec(dtq).Add(moveQty)
		newTV = dec(dtv).Add(value)
		if parseTime(dopen).Before(openedAt) {
			openAt = parseTime(dopen)
		}
		newAvg := decimal.Zero
		if newQty.IsPositive() {
			newAvg = newBasis.Div(newQty)
		}
		_, err = tx.ExecContext(ctx, `UPDATE holdings SET quantity=?,avg_cost=?,cost_basis_native=?,transferred_quantity=?,transferred_value_jpy=?,transfer_count=transfer_count+1,opened_at=?,updated_at=? WHERE id=?`,
			newQty.String(), newAvg.String(), newBasis.String(), newTQ.String(), newTV.String(), fmtTime(openAt), now, did)
	} else if errors.Is(err, sql.ErrNoRows) {
		did = NewID("hld")
		_, err = tx.ExecContext(ctx, `INSERT INTO holdings(id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`, did, in.ToAccountID, instr.ID, instr.LocalSymbol, instr.Name, instr.Market, instr.Currency,
			newQty.String(), avg.String(), movedBasis.String(), value.String(), moveQty.String(), fmtTime(openAt), now)
	} else {
		return err
	}
	if err != nil {
		return err
	}
	seq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,operation_seq,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("hmv"), in.FromAccountID, sourceHoldingID, instr.ID, "TRANSFER_OUT", moveQty.Neg().String(), "0", avg.String(), "transfer", in.FromAccountID, seq, now)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO holding_movements(id,account_id,holding_id,instrument_id,kind,quantity,price,avg_cost_after,ref_type,ref_id,operation_seq,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, NewID("hmv"), in.ToAccountID, did, instr.ID, "TRANSFER_IN", moveQty.String(), "0", avg.String(), "transfer", in.ToAccountID, seq, now)
	return err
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
