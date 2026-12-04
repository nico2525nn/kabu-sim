package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

type Order struct {
	ID                   string            `json:"id"`
	AccountID            string            `json:"accountId"`
	InstrumentID         string            `json:"instrumentId"`
	Symbol               string            `json:"symbol"`
	Name                 string            `json:"name"`
	Market               rules.Market      `json:"market"`
	Currency             money.Currency    `json:"currency"`
	Side                 trading.Side      `json:"side"`
	Product              rules.Product     `json:"product"`
	Effect               rules.Effect      `json:"effect"`
	Type                 trading.OrderType `json:"type"`
	Quantity             decimal.Decimal   `json:"-"`
	QuantityS            string            `json:"quantity"`
	AmountJPY            decimal.Decimal   `json:"-"`
	AmountJPYS           string            `json:"amountJpy"`
	FilledQuantity       decimal.Decimal   `json:"-"`
	FilledQuantityS      string            `json:"filledQuantity"`
	LimitPrice           decimal.Decimal   `json:"-"`
	LimitPriceS          string            `json:"limitPrice"`
	StopPrice            decimal.Decimal   `json:"-"`
	StopPriceS           string            `json:"stopPrice"`
	TakeProfitPrice      decimal.Decimal   `json:"-"`
	TakeProfitPriceS     string            `json:"takeProfitPrice"`
	StopLossPrice        decimal.Decimal   `json:"-"`
	StopLossPriceS       string            `json:"stopLossPrice"`
	Status               trading.Status    `json:"status"`
	TIF                  trading.TIF       `json:"tif"`
	ValidUntil           *time.Time        `json:"validUntil,omitempty"`
	Mode                 rules.Mode        `json:"mode"`
	SettlementCurrency   money.Currency    `json:"settlementCurrency"`
	Memo                 string            `json:"memo"`
	OCOGroup             string            `json:"ocoGroup,omitempty"`
	ParentID             string            `json:"parentId,omitempty"`
	ExitKind             string            `json:"exitKind,omitempty"`
	MarginPositionID     string            `json:"marginPositionId,omitempty"`
	ReservedCashAmount   decimal.Decimal   `json:"-"`
	ReservedCashAmountS  string            `json:"reservedCashAmount"`
	ReservedCashCurrency money.Currency    `json:"reservedCashCurrency"`
	ReservedQuantity     decimal.Decimal   `json:"-"`
	ReservedQuantityS    string            `json:"reservedQuantity"`
	RuleProfile          string            `json:"ruleProfile"`
	RuleVersion          string            `json:"ruleVersion"`
	Determination        string            `json:"determination,omitempty"`
	RejectReason         string            `json:"rejectReason,omitempty"`
	CreatedAt            time.Time         `json:"createdAt"`
	AcceptedAt           time.Time         `json:"acceptedAt"`
	UpdatedAt            time.Time         `json:"updatedAt"`
	ActivatedAt          *time.Time        `json:"activatedAt,omitempty"`
	TriggeredAt          *time.Time        `json:"triggeredAt,omitempty"`
	ExpiresAt            *time.Time        `json:"expiresAt,omitempty"`
	Version              int               `json:"version"`
}

type Fill struct {
	ID                 string          `json:"id"`
	OrderID            string          `json:"orderId"`
	AccountID          string          `json:"accountId"`
	InstrumentID       string          `json:"instrumentId"`
	Symbol             string          `json:"symbol"`
	Side               trading.Side    `json:"side"`
	Product            rules.Product   `json:"product"`
	Effect             rules.Effect    `json:"effect"`
	Quantity           decimal.Decimal `json:"-"`
	QuantityS          string          `json:"quantity"`
	Price              decimal.Decimal `json:"-"`
	PriceS             string          `json:"price"`
	Currency           money.Currency  `json:"currency"`
	FXRate             decimal.Decimal `json:"-"`
	FXRateS            string          `json:"fxRate"`
	FeeNative          decimal.Decimal `json:"-"`
	FeeNativeS         string          `json:"feeNative"`
	FeeJPY             decimal.Decimal `json:"-"`
	FeeJPYS            string          `json:"feeJpy"`
	SECFeeNative       decimal.Decimal `json:"-"`
	SECFeeNativeS      string          `json:"secFeeNative"`
	SettlementCurrency money.Currency  `json:"settlementCurrency"`
	SettledAmountJPY   decimal.Decimal `json:"-"`
	SettledAmountJPYS  string          `json:"settledAmountJpy"`
	SettledAmount      string          `json:"settledAmount,omitempty"`
	PriceBasis         string          `json:"priceBasis"`
	QuoteTime          time.Time       `json:"quoteTime"`
	MarketTime         time.Time       `json:"marketTime"`
	Determination      string          `json:"determination,omitempty"`
	MarginPositionID   string          `json:"marginPositionId,omitempty"`
	FilledAt           time.Time       `json:"filledAt"`
}

type Reservation struct {
	ID               string          `json:"id"`
	AccountID        string          `json:"accountId"`
	OrderID          string          `json:"orderId"`
	Kind             string          `json:"kind"`
	Currency         money.Currency  `json:"currency"`
	Amount           decimal.Decimal `json:"-"`
	AmountS          string          `json:"amount"`
	InstrumentID     string          `json:"instrumentId"`
	Quantity         decimal.Decimal `json:"-"`
	QuantityS        string          `json:"quantity"`
	MarginPositionID string          `json:"marginPositionId"`
	Status           string          `json:"status"`
	CreatedAt        time.Time       `json:"createdAt"`
}

func scanOrder(row interface{ Scan(...any) error }) (Order, error) {
	var o Order
	var qty, amt, filled, limit, stop, tp, sl, rca, rq string
	var valid, activated, triggered, expires sql.NullString
	var created, accepted, updated string
	err := row.Scan(&o.ID, &o.AccountID, &o.InstrumentID, &o.Symbol, &o.Name, &o.Market, &o.Currency, &o.Side, &o.Product, &o.Effect, &o.Type,
		&qty, &amt, &filled, &limit, &stop, &tp, &sl, &o.Status, &o.TIF, &valid, &o.Mode, &o.SettlementCurrency, &o.Memo, &o.OCOGroup, &o.ParentID,
		&o.ExitKind, &o.MarginPositionID, &rca, &o.ReservedCashCurrency, &rq, &o.RuleProfile, &o.RuleVersion, &o.Determination, &o.RejectReason,
		&created, &accepted, &updated, &activated, &triggered, &expires, &o.Version)
	if err != nil {
		return Order{}, err
	}
	o.Quantity, o.AmountJPY, o.FilledQuantity, o.LimitPrice, o.StopPrice = dec(qty), dec(amt), dec(filled), dec(limit), dec(stop)
	o.TakeProfitPrice, o.StopLossPrice, o.ReservedCashAmount, o.ReservedQuantity = dec(tp), dec(sl), dec(rca), dec(rq)
	o.QuantityS, o.AmountJPYS, o.FilledQuantityS, o.LimitPriceS, o.StopPriceS = qty, amt, filled, limit, stop
	o.TakeProfitPriceS, o.StopLossPriceS, o.ReservedCashAmountS, o.ReservedQuantityS = tp, sl, rca, rq
	o.CreatedAt, o.AcceptedAt, o.UpdatedAt = parseTime(created), parseTime(accepted), parseTime(updated)
	if valid.Valid {
		t := parseTime(valid.String)
		o.ValidUntil = &t
	}
	if activated.Valid {
		t := parseTime(activated.String)
		o.ActivatedAt = &t
	}
	if triggered.Valid {
		t := parseTime(triggered.String)
		o.TriggeredAt = &t
	}
	if expires.Valid {
		t := parseTime(expires.String)
		o.ExpiresAt = &t
	}
	return o, nil
}

var orderCols = `id,account_id,instrument_id,symbol,name,market,currency,side,product,effect,type,quantity,amount_jpy,filled_quantity,
limit_price,stop_price,take_profit_price,stop_loss_price,status,tif,valid_until,mode,settlement_currency,memo,oco_group,COALESCE(parent_id,''),
exit_kind,margin_position_id,reserved_cash_amount,reserved_cash_currency,reserved_quantity,rule_profile,rule_version,determination,reject_reason,
created_at,accepted_at,updated_at,activated_at,triggered_at,expires_at,version`

func (s *Store) InsertOrderTx(ctx context.Context, tx *sql.Tx, o *Order) error {
	if o.ID == "" {
		o.ID = NewID("ord")
	}
	if o.CreatedAt.IsZero() {
		o.CreatedAt = s.now()
	}
	if o.AcceptedAt.IsZero() {
		o.AcceptedAt = o.CreatedAt
	}
	o.UpdatedAt = s.now()
	o.Version = 1
	o.QuantityS, o.AmountJPYS, o.FilledQuantityS = o.Quantity.String(), o.AmountJPY.String(), o.FilledQuantity.String()
	o.LimitPriceS, o.StopPriceS = o.LimitPrice.String(), o.StopPrice.String()
	o.TakeProfitPriceS, o.StopLossPriceS = o.TakeProfitPrice.String(), o.StopLossPrice.String()
	o.ReservedCashAmountS, o.ReservedQuantityS = o.ReservedCashAmount.String(), o.ReservedQuantity.String()
	_, err := tx.ExecContext(ctx, `INSERT INTO orders(id,account_id,instrument_id,symbol,name,market,currency,side,product,effect,type,quantity,amount_jpy,filled_quantity,
		limit_price,stop_price,take_profit_price,stop_loss_price,status,tif,valid_until,mode,settlement_currency,memo,oco_group,parent_id,exit_kind,margin_position_id,
		reserved_cash_amount,reserved_cash_currency,reserved_quantity,rule_profile,rule_version,determination,reject_reason,created_at,accepted_at,updated_at,activated_at,triggered_at,expires_at,version)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		o.ID, o.AccountID, o.InstrumentID, o.Symbol, o.Name, o.Market, o.Currency, o.Side, o.Product, o.Effect, o.Type, o.Quantity.String(), o.AmountJPY.String(),
		o.FilledQuantity.String(), o.LimitPrice.String(), o.StopPrice.String(), o.TakeProfitPrice.String(), o.StopLossPrice.String(), o.Status, o.TIF,
		nullTimePtr(o.ValidUntil), o.Mode, o.SettlementCurrency, o.Memo, o.OCOGroup, nullString(o.ParentID), o.ExitKind, o.MarginPositionID,
		o.ReservedCashAmount.String(), o.ReservedCashCurrency, o.ReservedQuantity.String(), o.RuleProfile, o.RuleVersion, o.Determination, o.RejectReason,
		fmtTime(o.CreatedAt), fmtTime(o.AcceptedAt), fmtTime(o.UpdatedAt), nullTimePtr(o.ActivatedAt), nullTimePtr(o.TriggeredAt), nullTimePtr(o.ExpiresAt), 1)
	if err != nil {
		return err
	}
	return s.AddOrderEventTx(ctx, tx, o.ID, "ACCEPTED", "")
}

func nullTimePtr(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (s *Store) AddOrderEventTx(ctx context.Context, tx *sql.Tx, orderID, kind, detail string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO order_events(id,order_id,kind,detail,created_at) VALUES(?,?,?,?,?)`,
		NewID("oev"), orderID, kind, detail, fmtTime(s.now()))
	return err
}

func (s *Store) Order(ctx context.Context, id string) (Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, `SELECT `+orderCols+` FROM orders WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	return o, err
}

func (s *Store) OrderTx(ctx context.Context, tx *sql.Tx, id string) (Order, error) {
	o, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+` FROM orders WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	return o, err
}

func (s *Store) OrderOwned(ctx context.Context, userID, id string) (Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, `SELECT `+prefixCols("o.", orderCols)+` FROM orders o JOIN accounts a ON a.id=o.account_id WHERE o.id=? AND a.user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	return o, err
}

func prefixCols(prefix, cols string) string {
	parts := splitComma(cols)
	for i, p := range parts {
		if p == "" {
			continue
		}
		// Preserve COALESCE(...) expressions.
		if len(p) > 9 && p[:9] == "COALESCE(" {
			parts[i] = p
		} else {
			parts[i] = prefix + p
		}
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}

func splitComma(s string) []string {
	out := []string{}
	start := 0
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func (s *Store) ListOrders(ctx context.Context, accountID string, statuses []string, limit int) ([]Order, error) {
	return s.listOrders(ctx, accountID, statuses, limit, "")
}

func (s *Store) ListOrdersPage(ctx context.Context, accountID string, statuses []string, limit int, beforeID string) ([]Order, string, error) {
	if limit < 1 || limit > 499 {
		limit = 100
	}
	rows, err := s.listOrders(ctx, accountID, statuses, limit+1, beforeID)
	if err != nil {
		return nil, "", err
	}
	if len(rows) > limit {
		return rows[:limit], rows[limit-1].ID, nil
	}
	return rows, "", nil
}

func (s *Store) listOrders(ctx context.Context, accountID string, statuses []string, limit int, beforeID string) ([]Order, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args := []any{accountID}
	where := `account_id=?`
	if beforeID != "" {
		var createdAt string
		err := s.DB.QueryRowContext(ctx, `SELECT created_at FROM orders WHERE account_id=? AND id=?`, accountID, beforeID).Scan(&createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, Err("VALIDATION", "この口座の注文一覧を最初から開いてください", 400)
		}
		if err != nil {
			return nil, err
		}
		where += ` AND (created_at,id)<(?,?)`
		args = append(args, createdAt, beforeID)
	}
	if len(statuses) > 0 {
		where += ` AND status IN (`
		for i, st := range statuses {
			if i > 0 {
				where += ","
			}
			where += "?"
			args = append(args, st)
		}
		where += `)`
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE `+where+` ORDER BY created_at DESC,id DESC LIMIT ?`, args...)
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

func (s *Store) OpenOrdersForInstrument(ctx context.Context, instrumentID string) ([]Order, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE status IN ('PENDING','ACTIVE') AND instrument_id=? ORDER BY created_at`, instrumentID)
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

func (s *Store) OpenOrders(ctx context.Context) ([]Order, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE status IN ('PENDING','ACTIVE') ORDER BY created_at`)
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

func (s *Store) OrdersForOCO(ctx context.Context, tx *sql.Tx, group string) ([]Order, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE oco_group=? AND status IN ('PENDING','ACTIVE')`, group)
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

// OpenCloseOrdersForMarginPositionTx returns currently open close orders that
// reserve the given margin position. OCO siblings may have a different or
// empty margin_position_id on legacy rows; callers also cancel the sibling
// group after these rows.
func (s *Store) OpenCloseOrdersForMarginPositionTx(ctx context.Context, tx *sql.Tx, accountID, positionID string) ([]Order, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders
		WHERE account_id=? AND margin_position_id=? AND product=? AND effect=?
		AND status IN (?,?) ORDER BY created_at,id`,
		accountID, positionID, string(rules.Margin), string(rules.Close), string(trading.Pending), string(trading.Active))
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

func (s *Store) Children(ctx context.Context, tx *sql.Tx, parentID string) ([]Order, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orderCols+` FROM orders WHERE parent_id=? AND status IN ('PENDING','ACTIVE')`, parentID)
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

func (s *Store) UpdateOrderTx(ctx context.Context, tx *sql.Tx, o *Order, event, detail string) error {
	if event == "FILLED" && detail != "" {
		o.Determination = detail
	}
	o.UpdatedAt = s.now()
	o.Version++
	o.QuantityS, o.AmountJPYS, o.FilledQuantityS = o.Quantity.String(), o.AmountJPY.String(), o.FilledQuantity.String()
	o.LimitPriceS, o.StopPriceS = o.LimitPrice.String(), o.StopPrice.String()
	o.TakeProfitPriceS, o.StopLossPriceS = o.TakeProfitPrice.String(), o.StopLossPrice.String()
	o.ReservedCashAmountS, o.ReservedQuantityS = o.ReservedCashAmount.String(), o.ReservedQuantity.String()
	res, err := tx.ExecContext(ctx, `UPDATE orders SET status=?,filled_quantity=?,valid_until=?,updated_at=?,activated_at=?,triggered_at=?,expires_at=?,
		determination=?,reject_reason=?,version=? WHERE id=? AND version=?`,
		o.Status, o.FilledQuantity.String(), nullTimePtr(o.ValidUntil), fmtTime(o.UpdatedAt), nullTimePtr(o.ActivatedAt), nullTimePtr(o.TriggeredAt),
		nullTimePtr(o.ExpiresAt), o.Determination, o.RejectReason, o.Version, o.ID, o.Version-1)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	if event != "" {
		return s.AddOrderEventTx(ctx, tx, o.ID, event, detail)
	}
	return nil
}

func (s *Store) CancelOrderTx(ctx context.Context, tx *sql.Tx, o *Order, reason string) error {
	prev := o.Status
	o.Status = trading.Cancelled
	if err := s.UpdateOrderTx(ctx, tx, o, "CANCELLED", reason); err != nil {
		return err
	}
	return s.ReleaseReservationsTx(ctx, tx, o.ID, string(prev))
}

func (s *Store) InsertFillTx(ctx context.Context, tx *sql.Tx, f *Fill) error {
	if f.ID == "" {
		f.ID = NewID("fil")
	}
	if f.FilledAt.IsZero() {
		f.FilledAt = s.now()
	}
	f.QuantityS, f.PriceS, f.FXRateS = f.Quantity.String(), f.Price.String(), f.FXRate.String()
	f.FeeNativeS, f.FeeJPYS, f.SECFeeNativeS, f.SettledAmountJPYS = f.FeeNative.String(), f.FeeJPY.String(), f.SECFeeNative.String(), f.SettledAmountJPY.String()
	seq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO fills(id,order_id,account_id,instrument_id,symbol,side,product,effect,quantity,price,currency,fx_rate,
		fee_native,fee_jpy,sec_fee_native,settlement_currency,settled_amount_jpy,settled_amount,price_basis,quote_time,market_time,determination,margin_position_id,operation_seq,filled_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.ID, f.OrderID, f.AccountID, f.InstrumentID, f.Symbol, f.Side, f.Product, f.Effect, f.Quantity.String(), f.Price.String(), f.Currency,
		f.FXRate.String(), f.FeeNative.String(), f.FeeJPY.String(), f.SECFeeNative.String(), f.SettlementCurrency, f.SettledAmountJPY.String(), f.SettledAmount,
		f.PriceBasis, fmtTime(f.QuoteTime), fmtTime(f.MarketTime), f.Determination, f.MarginPositionID, seq, fmtTime(f.FilledAt))
	return err
}

func (s *Store) Fills(ctx context.Context, accountID, orderID string, limit int) ([]Fill, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where := `account_id=?`
	args := []any{accountID}
	if orderID != "" {
		where += ` AND order_id=?`
		args = append(args, orderID)
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT id,order_id,account_id,instrument_id,symbol,side,product,effect,quantity,price,currency,fx_rate,
		fee_native,fee_jpy,sec_fee_native,settlement_currency,settled_amount_jpy,settled_amount,price_basis,quote_time,market_time,determination,filled_at,COALESCE(margin_position_id,'')
		FROM fills WHERE `+where+` ORDER BY filled_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Fill{}
	for rows.Next() {
		var f Fill
		var qty, price, fx, fee, feey, sec, settled, qt, mt, at string
		if err := rows.Scan(&f.ID, &f.OrderID, &f.AccountID, &f.InstrumentID, &f.Symbol, &f.Side, &f.Product, &f.Effect, &qty, &price, &f.Currency, &fx,
			&fee, &feey, &sec, &f.SettlementCurrency, &settled, &f.SettledAmount, &f.PriceBasis, &qt, &mt, &f.Determination, &at, &f.MarginPositionID); err != nil {
			return nil, err
		}
		f.Quantity, f.Price, f.FXRate, f.FeeNative, f.FeeJPY, f.SECFeeNative, f.SettledAmountJPY = dec(qty), dec(price), dec(fx), dec(fee), dec(feey), dec(sec), dec(settled)
		f.QuantityS, f.PriceS, f.FXRateS, f.FeeNativeS, f.FeeJPYS, f.SECFeeNativeS, f.SettledAmountJPYS = qty, price, fx, fee, feey, sec, settled
		f.QuoteTime, f.MarketTime, f.FilledAt = parseTime(qt), parseTime(mt), parseTime(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) InsertReservationTx(ctx context.Context, tx *sql.Tx, r *Reservation) error {
	if r.ID == "" {
		r.ID = NewID("rsv")
	}
	now := s.now()
	r.CreatedAt = now
	if r.Status == "" {
		r.Status = "ACTIVE"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO reservations(id,account_id,order_id,kind,currency,amount,instrument_id,quantity,margin_position_id,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.AccountID, r.OrderID, r.Kind, r.Currency, r.Amount.String(), r.InstrumentID, r.Quantity.String(), r.MarginPositionID, r.Status, fmtTime(now), fmtTime(now))
	return err
}

func (s *Store) ReleaseReservationsTx(ctx context.Context, tx *sql.Tx, orderID, previousStatus string) error {
	if previousStatus == string(trading.Filled) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE reservations SET status='RELEASED',updated_at=? WHERE order_id=? AND status='ACTIVE'`, fmtTime(s.now()), orderID)
	return err
}

func (s *Store) ReservedCashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT amount FROM reservations WHERE account_id=? AND kind='CASH' AND currency=? AND status='ACTIVE'`, accountID, ccy)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(a))
	}
	return total, rows.Err()
}

func (s *Store) ReservedSharesTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE account_id=? AND kind='SHARES' AND instrument_id=? AND margin_position_id='' AND status='ACTIVE'`, accountID, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}

func (s *Store) ReservedPositionTx(ctx context.Context, tx *sql.Tx, positionID string) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT quantity FROM reservations WHERE margin_position_id=? AND status='ACTIVE'`, positionID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return decimal.Zero, err
		}
		total = total.Add(dec(q))
	}
	return total, rows.Err()
}

func (s *Store) AvailableCashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	bal, err := s.cashTx(ctx, tx, accountID, ccy)
	if err != nil {
		return decimal.Zero, err
	}
	reserved, err := s.ReservedCashTx(ctx, tx, accountID, ccy)
	if err != nil {
		return decimal.Zero, err
	}
	return bal.Sub(reserved), nil
}

func (s *Store) AvailableHoldingTx(ctx context.Context, tx *sql.Tx, accountID, instrumentID string) (decimal.Decimal, error) {
	var qty string
	err := tx.QueryRowContext(ctx, `SELECT quantity FROM holdings WHERE account_id=? AND instrument_id=?`, accountID, instrumentID).Scan(&qty)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, nil
	}
	if err != nil {
		return decimal.Zero, err
	}
	reserved, err := s.ReservedSharesTx(ctx, tx, accountID, instrumentID)
	if err != nil {
		return decimal.Zero, err
	}
	return dec(qty).Sub(reserved), nil
}

func (s *Store) AvailableCash(ctx context.Context, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	var out decimal.Decimal
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		out, e = s.AvailableCashTx(ctx, tx, accountID, ccy)
		return e
	})
	return out, err
}

func (s *Store) AvailableHolding(ctx context.Context, accountID, instrumentID string) (decimal.Decimal, error) {
	var out decimal.Decimal
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		out, e = s.AvailableHoldingTx(ctx, tx, accountID, instrumentID)
		return e
	})
	return out, err
}

func (s *Store) MarginPosition(ctx context.Context, id string) (MarginPosition, error) {
	var out MarginPosition
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		out, e = s.MarginPositionTx(ctx, tx, id)
		return e
	})
	return out, err
}

func (s *Store) AvailableMarginPosition(ctx context.Context, positionID string) (decimal.Decimal, error) {
	var out decimal.Decimal
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		p, e := s.MarginPositionTx(ctx, tx, positionID)
		if e != nil {
			return e
		}
		if p.Status != "OPEN" {
			return ErrNotFound
		}
		reserved, e := s.ReservedPositionTx(ctx, tx, positionID)
		if e != nil {
			return e
		}
		out = p.Quantity.Sub(reserved)
		return nil
	})
	return out, err
}

func (s *Store) MarginPositionTx(ctx context.Context, tx *sql.Tx, id string) (MarginPosition, error) { // Reuse the row scanner by querying a single row.
	rows, err := tx.QueryContext(ctx, `SELECT id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
		accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,opened_at,original_opened_at,
		closed_at,close_price,close_fx,close_reason,rule_profile,rule_version FROM margin_positions WHERE id=?`, id)
	if err != nil {
		return MarginPosition{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return MarginPosition{}, ErrNotFound
	}
	var p MarginPosition
	var qty, entry, fx, dep, ai, ab, rp, tv, opened, original string
	var closed, closePrice, closeFX sql.NullString
	if err := rows.Scan(&p.ID, &p.AccountID, &p.InstrumentID, &p.Symbol, &p.Name, &p.Market, &p.Currency, &p.Side, &qty, &entry, &fx, &dep,
		&ai, &ab, &rp, &tv, &p.TransferCount, &p.Status, &opened, &original, &closed, &closePrice, &closeFX, &p.CloseReason, &p.RuleProfile, &p.RuleVersion); err != nil {
		return MarginPosition{}, err
	}
	p.Quantity, p.EntryPrice, p.FXRateOpen, p.DepositJPY = dec(qty), dec(entry), dec(fx), dec(dep)
	p.AccruedInterestJPY, p.AccruedBorrowJPY, p.RealizedPNLJPY, p.TransferredValueJPY = dec(ai), dec(ab), dec(rp), dec(tv)
	p.QuantityS, p.EntryPriceS, p.FXRateOpenS, p.DepositJPYS = qty, entry, fx, dep
	p.AccruedInterestJPYS, p.AccruedBorrowJPYS, p.RealizedPNLJPYS, p.TransferredValueJPYS = ai, ab, rp, tv
	p.OpenedAt, p.OriginalOpenedAt = parseTime(opened), parseTime(original)
	if closePrice.Valid {
		p.ClosePrice, p.ClosePriceS = dec(closePrice.String), closePrice.String
	}
	if closeFX.Valid {
		p.CloseFX = dec(closeFX.String)
	}
	if closed.Valid {
		t := parseTime(closed.String)
		p.ClosedAt = &t
	}
	return p, rows.Err()
}
