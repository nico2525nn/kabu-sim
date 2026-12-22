package storage

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type CorporateAction struct {
	ID              string          `json:"id"`
	ActionKey       string          `json:"actionKey"`
	InstrumentID    string          `json:"instrumentId"`
	ActionType      string          `json:"actionType"`
	ExDate          string          `json:"exDate"`
	PayDate         string          `json:"payDate,omitempty"`
	Ratio           decimal.Decimal `json:"-"`
	RatioS          string          `json:"ratio"`
	CashAmount      decimal.Decimal `json:"-"`
	CashAmountS     string          `json:"cashAmount"`
	Currency        money.Currency  `json:"currency"`
	Status          string          `json:"status"`
	Source          string          `json:"source"`
	ProviderVersion string          `json:"providerVersion"`
	PayloadJSON     string          `json:"-"`
	DiscoveredAt    time.Time       `json:"discoveredAt"`
	AppliedAt       *time.Time      `json:"appliedAt,omitempty"`
}

func (s *Store) UpsertCorporateAction(ctx context.Context, a CorporateAction) (CorporateAction, error) {
	if a.ActionKey == "" {
		return CorporateAction{}, Err("VALIDATION", "corporate action key is required", 400)
	}
	existing, err := s.corporateActionByKey(ctx, a.ActionKey)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return CorporateAction{}, err
	}
	if err == nil && existing.AppliedAt != nil {
		// An applied action is immutable provenance. Exact refreshes are
		// idempotent; any economic/payload correction is explicitly rejected
		// until a revision/compensating-effect model exists.
		if existing.InstrumentID == a.InstrumentID && existing.ActionType == a.ActionType && existing.ExDate == a.ExDate &&
			existing.PayDate == a.PayDate && existing.Ratio.Equal(a.Ratio) && existing.CashAmount.Equal(a.CashAmount) &&
			existing.Currency == a.Currency && existing.Source == a.Source && existing.ProviderVersion == a.ProviderVersion &&
			existing.PayloadJSON == a.PayloadJSON {
			return existing, nil
		}
		return CorporateAction{}, Err("CORPORATE_ACTION_IMMUTABLE", "applied corporate action is immutable; create a revision instead", 409)
	}
	if a.Ratio.IsZero() {
		a.Ratio = decimal.NewFromInt(1)
	}
	now := s.now()
	a.DiscoveredAt = now
	a.ID = NewID("cax")
	status := a.Status
	if status == "" {
		status = "SCHEDULED"
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO corporate_actions(id,action_key,instrument_id,action_type,ex_date,pay_date,ratio,cash_amount,currency,status,source,provider_version,payload_json,discovered_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(action_key) DO UPDATE SET ex_date=excluded.ex_date,pay_date=excluded.pay_date,ratio=excluded.ratio,cash_amount=excluded.cash_amount,
		currency=excluded.currency,status=CASE WHEN corporate_actions.applied_at IS NULL THEN excluded.status ELSE corporate_actions.status END,
		source=excluded.source,provider_version=excluded.provider_version,payload_json=excluded.payload_json`,
		a.ID, a.ActionKey, a.InstrumentID, a.ActionType, a.ExDate, nullString(a.PayDate), a.Ratio.String(), a.CashAmount.String(), a.Currency,
		status, a.Source, a.ProviderVersion, a.PayloadJSON, fmtTime(now))
	if err != nil {
		return CorporateAction{}, err
	}
	return s.corporateActionByKey(ctx, a.ActionKey)
}

func (s *Store) corporateActionByKey(ctx context.Context, key string) (CorporateAction, error) {
	var a CorporateAction
	var pay sql.NullString
	var applied timeColumn
	var ratio, cash decColumn
	var discovered timeColumn
	err := s.DB.QueryRowContext(ctx, `SELECT id,action_key,instrument_id,action_type,ex_date,pay_date,ratio,cash_amount,currency,status,source,provider_version,payload_json,discovered_at,applied_at
		FROM corporate_actions WHERE action_key=?`, key).Scan(&a.ID, &a.ActionKey, &a.InstrumentID, &a.ActionType, &a.ExDate, &pay, &ratio, &cash, &a.Currency,
		&a.Status, &a.Source, &a.ProviderVersion, &a.PayloadJSON, &discovered, &applied)
	if errors.Is(err, sql.ErrNoRows) {
		return CorporateAction{}, ErrNotFound
	}
	if err != nil {
		return CorporateAction{}, err
	}
	a.Ratio, a.CashAmount = dec(ratio), dec(cash)
	a.RatioS, a.CashAmountS = ratio.text, cash.text
	a.DiscoveredAt = parseTime(discovered)
	if pay.Valid {
		a.PayDate = pay.String
	}
	a.AppliedAt = applied.ptr()
	return a, nil
}

func (s *Store) CorporateActionByID(ctx context.Context, id string) (CorporateAction, error) {
	var key string
	if err := s.DB.QueryRowContext(ctx, `SELECT action_key FROM corporate_actions WHERE id=?`, id).Scan(&key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CorporateAction{}, ErrNotFound
		}
		return CorporateAction{}, err
	}
	return s.corporateActionByKey(ctx, key)
}

// PendingCorporateActions returns splits whose ex-date has passed and
// dividends whose verified pay date has passed. Dividends without a verified
// payment date are deliberately excluded from cash creation.
func (s *Store) PendingCorporateActions(ctx context.Context) ([]CorporateAction, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM corporate_actions WHERE applied_at IS NULL ORDER BY ex_date,id`)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	out := []CorporateAction{}
	now := s.now()
	for _, id := range ids {
		a, err := s.CorporateActionByID(ctx, id)
		var effective time.Time
		if err == nil {
			effective, err = s.pendingEffective(ctx, a)
		}
		if errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNotFound) {
			// The others must not wait for this one.
			slog.Error("corporate action cannot be applied", "action", id, "error", err)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !now.Before(effective) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Store) pendingEffective(ctx context.Context, a CorporateAction) (time.Time, error) {
	var effective time.Time
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		effective, e = s.actionEffectiveStart(ctx, tx, a)
		return e
	})
	return effective, err
}

func (s *Store) today() string {
	return s.now().UTC().Format("2006-01-02")
}

// ApplyCorporateAction applies one versioned action exactly once per affected
// entity. Existing order prices/costs/transfer basis are adjusted; historical
// bar rows are never mutated (Yahoo bars already carry their own adjustment
// basis).
func (s *Store) ApplyCorporateAction(ctx context.Context, id string) (int, error) {
	applied := 0
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var a CorporateAction
		var pay, discovered, appliedAt sql.NullString
		var ratio, cash decColumn
		err := tx.QueryRowContext(ctx, `SELECT id,action_key,instrument_id,action_type,ex_date,pay_date,ratio,cash_amount,currency,status,source,provider_version,payload_json,discovered_at,applied_at
			FROM corporate_actions WHERE id=?`, id).Scan(&a.ID, &a.ActionKey, &a.InstrumentID, &a.ActionType, &a.ExDate, &pay, &ratio, &cash, &a.Currency,
			&a.Status, &a.Source, &a.ProviderVersion, &a.PayloadJSON, &discovered, &appliedAt)
		if err != nil {
			return err
		}
		if appliedAt.Valid {
			return nil
		}
		a.Ratio, a.CashAmount = dec(ratio), dec(cash)
		a.RatioS, a.CashAmountS = ratio.text, cash.text
		if pay.Valid {
			a.PayDate = pay.String
		}
		// Applicability is a market-local effective instant. Direct callers
		// cannot bypass the ex-date by invoking ApplyCorporateAction early.
		effective, err := s.actionEffectiveStart(ctx, tx, a)
		if err != nil {
			return err
		}
		if s.now().Before(effective) {
			return nil
		}
		canMarkApplied := true
		if a.ActionType == "SPLIT" {
			n, err := s.applySplitTx(ctx, tx, a)
			if err != nil {
				return err
			}
			applied += n
		} else if a.ActionType == "DIVIDEND" {
			// The ex-date snapshot is persisted before any cash movement. A
			// dividend pays only after a verified pay date has arrived; a late
			// discovery still reconstructs who owned/was short at the ex-date.
			payAt, hasPay, perr := s.actionPayStart(ctx, tx, a)
			if perr != nil {
				return perr
			}
			payReady := pay.Valid && hasPay && !a.CashAmount.IsZero() && !s.now().Before(payAt)
			status := "EX_DATE_TRACKED_AWAITING_PAY_DATE"
			if !pay.Valid {
				status = "NO_VERIFIED_PAY_DATE"
			} else if a.CashAmount.IsZero() {
				status = "AWAITING_VERIFIED_AMOUNT"
			}
			if err := s.ensureDividendEntitlementsTx(ctx, tx, a, status); err != nil {
				return err
			}
			if !payReady {
				canMarkApplied = false
			} else {
				n, err := s.applyDividendFromEntitlementsTx(ctx, tx, a)
				if err != nil {
					return err
				}
				applied += n
			}
		}
		if canMarkApplied {
			_, err = tx.ExecContext(ctx, `UPDATE corporate_actions SET applied_at=?,status='APPLIED',version=version+1 WHERE id=?`, fmtTime(s.now()), id)
			return err
		}
		return nil
	})
	return applied, err
}

func (s *Store) appliedEntityTx(ctx context.Context, tx *sql.Tx, actionID, kind, entityID string) (bool, error) {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM corporate_action_applications WHERE action_id=? AND entity_type=? AND entity_id=?`, actionID, kind, entityID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) recordApplicationTx(ctx context.Context, tx *sql.Tx, actionID, kind, entityID, accountID, qb, qa, pb, pa string) error {
	if ok, err := s.appliedEntityTx(ctx, tx, actionID, kind, entityID); err != nil || ok {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO corporate_action_applications(action_id,entity_type,entity_id,account_id,quantity_before,quantity_after,price_before,price_after,applied_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, actionID, kind, entityID, accountID, qb, qa, pb, pa, fmtTime(s.now()))
	return err
}

func (s *Store) applySplitTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	n, err := s.reconcileSpotSplitTx(ctx, tx, a)
	if err != nil {
		return 0, err
	}
	marginN, err := s.reconcileMarginLineagesTx(ctx, tx, a)
	if err != nil {
		return n, err
	}
	n += marginN
	effective, err := s.actionEffectiveStart(ctx, tx, a)
	if err != nil {
		return n, err
	}
	// Reservations are updated through the owning open orders below.
	orows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE instrument_id=? AND status IN ('PENDING','ACTIVE')`, a.InstrumentID)
	if err != nil {
		return n, err
	}
	os := []Order{}
	for orows.Next() {
		o, err := scanOrder(orows)
		if err != nil {
			orows.Close()
			return n, err
		}
		os = append(os, o)
	}
	if err := closeRows(orows); err != nil {
		return 0, err
	}
	for _, o := range os {
		// Orders accepted after the ex-date already use post-split quantities
		// and prices. Do not rewrite them or their reservations.
		accepted := o.AcceptedAt
		if accepted.IsZero() {
			accepted = o.CreatedAt
		}
		if !accepted.Before(effective) {
			continue
		}
		ok, err := s.appliedEntityTx(ctx, tx, a.ID, "ORDER", o.ID)
		if err != nil {
			return n, err
		}
		if ok {
			continue
		}
		newQty := o.Quantity.Mul(a.Ratio)
		newReservedQty := o.ReservedQuantity.Mul(a.Ratio)
		divPrice := func(v decimal.Decimal) string {
			if v.IsZero() {
				return v.String()
			}
			return v.Div(a.Ratio).String()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET quantity=?,reserved_quantity=?,limit_price=?,stop_price=?,take_profit_price=?,stop_loss_price=?,updated_at=? WHERE id=?`,
			decs(newQty), decs(newReservedQty), divPrice(o.LimitPrice), divPrice(o.StopPrice), divPrice(o.TakeProfitPrice), divPrice(o.StopLossPrice), fmtTime(s.now()), o.ID); err != nil {
			return n, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reservations SET quantity=?,updated_at=? WHERE order_id=? AND status='ACTIVE' AND kind='SHARES'`, decs(newReservedQty), fmtTime(s.now()), o.ID); err != nil {
			return n, err
		}
		if err := s.recordApplicationTx(ctx, tx, a.ID, "ORDER", o.ID, o.AccountID, o.Quantity.String(), decs(newQty), o.LimitPrice.String(), divPrice(o.LimitPrice)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// dividendSnapshotEvent is one authoritative ownership change. Events are
// ordered by effective time; splits are inserted at their ex-date so a late
// provider announcement does not depend on when the collector discovered it.
type dividendSnapshotEvent struct {
	at       time.Time
	priority int
	kind     string // SPLIT, SPOT, MARGIN, MARGIN_TRANSFER
	account  string
	other    string
	quantity decimal.Decimal
	ratio    decimal.Decimal
	side     string
}

// dividendEntitlementsTx reconstructs signed share ownership at the start of
// the ex-date from holding movements, margin fills and margin transfers. It
// never uses today's holdings, so selling, covering or transferring before a
// late dividend announcement does not lose or duplicate the entitlement.
//
// Trade-date model: a position bought before the ex-date is entitled; a trade
// on/after the ex-date is not. Settlement (T+1/T+2) is not modelled.
func (s *Store) dividendEntitlementsTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (map[string]decimal.Decimal, error) {
	in, err := s.InstrumentTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return nil, err
	}
	cutoff, err := s.marketLocalStart(in.Market, a.ExDate)
	if err != nil {
		return nil, err
	}
	events := []dividendSnapshotEvent{}

	splits, err := s.splitsTx(ctx, tx, a.InstrumentID)
	if err != nil {
		return nil, err
	}
	for _, sp := range splits {
		if !sp.at.After(cutoff) {
			events = append(events, dividendSnapshotEvent{at: sp.at, priority: 0, kind: "SPLIT", ratio: sp.ratio})
		}
	}

	rows, err := tx.QueryContext(ctx, `SELECT account_id,kind,quantity,created_at FROM holding_movements
		WHERE instrument_id=? AND kind IN ('BUY','SELL','TRANSFER_IN','TRANSFER_OUT') AND created_at<?`, a.InstrumentID, fmtCutoff(cutoff))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var account, kind string
		var qty decColumn
		var created timeColumn
		if err := rows.Scan(&account, &kind, &qty, &created); err != nil {
			rows.Close()
			return nil, err
		}
		q := dec(qty)
		// SELL is stored as a positive trade quantity; transfer movements are
		// already signed (TRANSFER_OUT is negative).
		if kind == "SELL" {
			q = q.Neg()
		}
		events = append(events, dividendSnapshotEvent{at: parseTime(created), priority: 2, kind: "SPOT", account: account, quantity: q})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	rows, err = tx.QueryContext(ctx, `SELECT account_id,side,quantity,filled_at FROM fills
		WHERE instrument_id=? AND product='MARGIN' AND filled_at<?`, a.InstrumentID, fmtCutoff(cutoff))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var account, side string
		var qty decColumn
		var filled timeColumn
		if err := rows.Scan(&account, &side, &qty, &filled); err != nil {
			rows.Close()
			return nil, err
		}
		q := dec(qty)
		if side == "SELL" {
			q = q.Neg()
		}
		events = append(events, dividendSnapshotEvent{at: parseTime(filled), priority: 3, kind: "MARGIN", account: account, quantity: q})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	rows, err = tx.QueryContext(ctx, `SELECT t.from_account_id,t.to_account_id,ti.quantity,t.created_at,mp.side
		FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
		JOIN margin_positions mp ON mp.id=ti.margin_position_id
		WHERE ti.kind='MARGIN' AND ti.instrument_id=? AND t.status='COMPLETED' AND t.created_at<?`, a.InstrumentID, fmtCutoff(cutoff))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var from, to, side string
		var qty decColumn
		var created timeColumn
		if err := rows.Scan(&from, &to, &qty, &created, &side); err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, dividendSnapshotEvent{at: parseTime(created), priority: 4, kind: "MARGIN_TRANSFER", account: from, other: to, quantity: dec(qty), side: side})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	sort.SliceStable(events, func(i, j int) bool {
		if events[i].at.Equal(events[j].at) {
			return events[i].priority < events[j].priority
		}
		return events[i].at.Before(events[j].at)
	})

	balances := map[string]decimal.Decimal{}
	add := func(account string, q decimal.Decimal) {
		balances[account] = balances[account].Add(q)
	}
	for _, e := range events {
		switch e.kind {
		case "SPLIT":
			for account, q := range balances {
				balances[account] = q.Mul(e.ratio)
			}
		case "SPOT", "MARGIN":
			add(e.account, e.quantity)
		case "MARGIN_TRANSFER":
			signed := e.quantity
			if e.side == "SHORT" {
				signed = signed.Neg()
			}
			add(e.account, signed.Neg())
			add(e.other, signed)
		}
	}
	out := map[string]decimal.Decimal{}
	for account, q := range balances {
		if !q.IsZero() {
			out[account] = q
		}
	}
	return out, nil
}

func (s *Store) ensureDividendEntitlementsTx(ctx context.Context, tx *sql.Tx, a CorporateAction, status string) error {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM corporate_action_entitlements WHERE action_id=?`, a.ID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	snapshot, err := s.dividendEntitlementsTx(ctx, tx, a)
	if err != nil {
		return err
	}
	for account, qty := range snapshot {
		_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO corporate_action_entitlements(action_id,account_id,instrument_id,quantity,status,cash_created,recorded_at)
			VALUES(?,?,?,?,?, '0', ?)`, a.ID, account, a.InstrumentID, decs(qty), status, fmtTime(s.now()))
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyDividendFromEntitlementsTx(ctx context.Context, tx *sql.Tx, a CorporateAction) (int, error) {
	if !a.CashAmount.IsPositive() {
		return 0, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT account_id,quantity FROM corporate_action_entitlements WHERE action_id=? AND status<>'PAID' ORDER BY account_id`, a.ID)
	if err != nil {
		return 0, err
	}
	type row struct {
		account string
		qty     decColumn
	}
	rs := []row{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.account, &r.qty); err != nil {
			rows.Close()
			return 0, err
		}
		rs = append(rs, r)
	}
	if err := closeRows(rows); err != nil {
		return 0, err
	}
	if len(rs) == 0 {
		return 0, nil
	}
	n := 0
	for _, r := range rs {
		qty := dec(r.qty)
		applied, err := s.appliedEntityTx(ctx, tx, a.ID, "DIVIDEND_ACCOUNT", r.account)
		if err != nil {
			return n, err
		}
		amount := qty.Mul(a.CashAmount).Round(a.Currency.Scale())
		if !applied && !amount.IsZero() {
			if err := s.addCashTx(ctx, tx, r.account, a.Currency, amount, "DIVIDEND", a.ID); err != nil {
				return n, err
			}
			if err := s.recordApplicationTx(ctx, tx, a.ID, "DIVIDEND_ACCOUNT", r.account, r.account, decs(qty), "0", a.CashAmountS, decs(amount)); err != nil {
				return n, err
			}
			n++
		}
		if _, err := tx.ExecContext(ctx, `UPDATE corporate_action_entitlements SET status='PAID',cash_created=? WHERE action_id=? AND account_id=?`, decs(amount), a.ID, r.account); err != nil {
			return n, err
		}
	}
	return n, nil
}
