package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
)

type CashBalance struct {
	Currency money.Currency  `json:"currency"`
	Amount   decimal.Decimal `json:"-"`
	AmountS  string          `json:"amount"`
}

func (s *Store) cashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency) (decimal.Decimal, error) {
	var amt decColumn
	err := tx.QueryRowContext(ctx, `SELECT amount FROM cash_balances WHERE account_id=? AND currency=?`, accountID, ccy).Scan(&amt)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, nil
	}
	return dec(amt), err
}

func (s *Store) addCashTx(ctx context.Context, tx *sql.Tx, accountID string, ccy money.Currency, delta decimal.Decimal, kind, refID string) error {
	now := fmtTime(s.now())
	balance, err := s.cashTx(ctx, tx, accountID, ccy)
	if err != nil {
		return err
	}
	next := balance.Add(delta)
	if next.Abs().GreaterThan(maxFor(ccy)) {
		return Err("AMOUNT_LIMIT", "金額が大きすぎます", 400)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO cash_balances(account_id,currency,amount,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(account_id,currency) DO UPDATE SET amount=excluded.amount,updated_at=excluded.updated_at`,
		accountID, ccy, decs(next), now); err != nil {
		return err
	}
	fundingKinds := map[string]bool{"INITIAL_DEPOSIT": true, "DEPOSIT": true, "TRANSFER_IN": true, "TRANSFER_OUT": true, "NEGATIVE_EQUITY_WRITE": true}
	amountJPY := ""
	if fundingKinds[kind] {
		j, err := s.fundingJPYTx(ctx, tx, ccy, delta)
		if err != nil {
			return err
		}
		amountJPY = j.String()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,amount_jpy,ref_type,ref_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, NewID("led"), accountID, kind, ccy, decs(delta), amountJPY, "command", refID, now)
	return err
}

func maxFor(ccy money.Currency) decimal.Decimal {
	if ccy == money.USD {
		return maxUSDAmount
	}
	return maxJPYAmount
}

func validateAmountCap(m money.Money) error {
	if !m.Amount.GreaterThan(maxFor(m.Currency)) {
		return nil
	}
	if m.Currency == money.USD {
		return Err("AMOUNT_LIMIT", "金額は100億ドル以下にしてください", 400)
	}
	return Err("AMOUNT_LIMIT", "金額は1,000兆円以下にしてください", 400)
}

// Deposit adds external virtual funds and updates the time-weighted return
// chain so the deposit itself is not counted as investment performance.
func (s *Store) Deposit(ctx context.Context, userID, accountID string, amount money.Money) (Account, error) {
	var acc Account
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		acc, e = s.DepositTx(ctx, tx, userID, accountID, amount)
		return e
	})
	return acc, err
}

func (s *Store) DepositTx(ctx context.Context, tx *sql.Tx, userID, accountID string, amount money.Money) (Account, error) {
	acc, err := s.AccountOwnedTx(ctx, tx, userID, accountID)
	if err != nil {
		return Account{}, err
	}
	if amount.IsZero() || amount.IsNegative() {
		return Account{}, Err("VALIDATION", "入金額は0より大きい金額にしてください", 400)
	}
	if err := validateAmountCap(amount); err != nil {
		return Account{}, err
	}
	if _, err := s.accrueMarginAccountAsOfTx(ctx, tx, accountID, s.now()); err != nil {
		return Account{}, err
	}
	before, err := s.EquityTx(ctx, tx, accountID)
	if err != nil {
		return Account{}, err
	}
	if err := s.addCashTx(ctx, tx, accountID, amount.Currency, amount.Amount.Round(amount.Currency.Scale()), "DEPOSIT", NewID("dep")); err != nil {
		return Account{}, err
	}
	after, err := s.EquityTx(ctx, tx, accountID)
	if err != nil {
		return Account{}, err
	}
	funding, err := s.fundingJPYTx(ctx, tx, amount.Currency, amount.Amount.Round(amount.Currency.Scale()))
	if err != nil {
		return Account{}, err
	}
	if err := s.applyFlowTxRef(ctx, tx, accountID, before, funding, after, "DEPOSIT", ""); err != nil {
		return Account{}, err
	}
	return acc, nil
}

func (s *Store) depositFinalizeTx(ctx context.Context, tx *sql.Tx, acc Account, amount money.Money) ([]byte, error) {
	if s.DepositFinalize == nil {
		return []byte(mustJSON(map[string]any{"account": acc})), nil
	}
	return s.DepositFinalize(ctx, tx, acc, amount)
}

// DepositReceipt deposits and returns the response body; replayed is true when
// the command had already run.
func (s *Store) DepositReceipt(ctx context.Context, userID, accountID string, amount money.Money, cmd *IdemCommand) (body json.RawMessage, replayed bool, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if replayed, err = s.ReplayTx(ctx, tx, userID, cmd, &body); err != nil || replayed {
			return err
		}
		acc, err := s.DepositTx(ctx, tx, userID, accountID, amount)
		if err != nil {
			return err
		}
		if body, err = s.depositFinalizeTx(ctx, tx, acc, amount); err != nil {
			return err
		}
		return s.SaveReceiptTx(ctx, tx, userID, cmd, 200, body)
	})
	return body, replayed, err
}

func (s *Store) CashBalances(ctx context.Context, accountID string) ([]CashBalance, error) {
	return s.cashBalances(ctx, s.DB, accountID)
}

func (s *Store) CashBalancesTx(ctx context.Context, tx *sql.Tx, accountID string) ([]CashBalance, error) {
	return s.cashBalances(ctx, tx, accountID)
}

func (s *Store) cashBalances(ctx context.Context, q querier, accountID string) ([]CashBalance, error) {
	rows, err := q.QueryContext(ctx, `SELECT currency,amount FROM cash_balances WHERE account_id=? ORDER BY currency`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CashBalance{}
	for rows.Next() {
		var c CashBalance
		var amt decColumn
		if err := rows.Scan(&c.Currency, &amt); err != nil {
			return nil, err
		}
		c.Amount, c.AmountS = dec(amt), amt.text
		out = append(out, c)
	}
	return out, rows.Err()
}

// NetFundingJPYTx sums external funding events in JPY. Account transfers are
// external to the destination account even though they are internal to the
// user; trading P&L, fees and conversions are excluded.
func (s *Store) NetFundingJPYTx(ctx context.Context, tx *sql.Tx, accountID string, fx decimal.Decimal) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT currency,amount,COALESCE(amount_jpy,'') FROM ledger_entries WHERE account_id=? AND kind IN
		('INITIAL_DEPOSIT','DEPOSIT','TRANSFER_IN','TRANSFER_OUT','NEGATIVE_EQUITY_WRITE')`, accountID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	total := decimal.Zero
	for rows.Next() {
		var ccy string
		var amountJPY, amount decColumn
		if err := rows.Scan(&ccy, &amount, &amountJPY); err != nil {
			return decimal.Zero, err
		}
		v := dec(amountJPY)
		if amountJPY.text == "" {
			v = dec(amount)
			if ccy == "USD" {
				v = v.Mul(fx)
			}
		}
		// Ledger amounts are signed. TRANSFER_OUT is negative and TRANSFER_IN
		// positive, so summing is correct and does not double the sign.
		total = total.Add(v)
	}
	return total.Round(0), rows.Err()
}

func (s *Store) Ledger(ctx context.Context, accountID string, limit int) ([]map[string]any, error) {
	return s.ledger(ctx, s.DB, accountID, limit)
}

func (s *Store) LedgerTx(ctx context.Context, tx *sql.Tx, accountID string, limit int) ([]map[string]any, error) {
	return s.ledger(ctx, tx, accountID, limit)
}

func (s *Store) ledger(ctx context.Context, q querier, accountID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := q.QueryContext(ctx, `SELECT kind,currency,amount,instrument_id,quantity,ref_type,ref_id,memo,created_at
		FROM ledger_entries WHERE account_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var kind, ccy, amount, iid, qty, rt, rid, memo, at string
		if err := rows.Scan(&kind, &ccy, &amount, &iid, &qty, &rt, &rid, &memo, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"kind": kind, "currency": ccy, "amount": amount, "instrumentId": iid, "quantity": qty,
			"refType": rt, "refId": rid, "memo": memo, "createdAt": at})
	}
	return out, rows.Err()
}
