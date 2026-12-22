package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

// Technical caps, far above any practice account.
var (
	maxJPYAmount = decimal.RequireFromString("1000000000000000") // ¥1 quadrillion
	maxUSDAmount = decimal.RequireFromString("10000000000")      // $10 billion
	MaxQuantity  = decimal.RequireFromString("1000000000")
)

type Account struct {
	ID              string         `json:"id"`
	UserID          string         `json:"-"`
	Name            string         `json:"name"`
	Mode            rules.Mode     `json:"mode"`
	InitialCurrency money.Currency `json:"initialCurrency"`
	RuleProfile     string         `json:"ruleProfile"`
	RuleVersion     string         `json:"ruleVersion"`
	Version         int            `json:"version"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
}

func (s *Store) CreateAccount(ctx context.Context, userID, name string, mode rules.Mode, initial money.Money) (Account, error) {
	return s.CreateAccountWithKey(ctx, userID, name, mode, initial, nil)
}

func (s *Store) CreateAccountWithKey(ctx context.Context, userID, name string, mode rules.Mode, initial money.Money, meta *IdemCommand) (Account, error) {
	if !mode.Valid() {
		return Account{}, Err("VALIDATION", "mode must be EASY or FULL", 400)
	}
	if !initial.Currency.Valid() || initial.IsNegative() {
		return Account{}, Err("VALIDATION", "初期資金は0以上の半角数字で入力してください", 400)
	}
	if err := validateAmountCap(initial); err != nil {
		return Account{}, err
	}
	now := s.now()
	if name == "" {
		name = "口座"
	}
	acc := Account{ID: NewID("acc"), UserID: userID, Name: name, Mode: mode, InitialCurrency: initial.Currency,
		RuleProfile: s.Rules.ID, RuleVersion: s.Rules.Version, Version: 1, CreatedAt: now, UpdatedAt: now}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var saved struct {
			Account Account `json:"account"`
		}
		if done, err := s.ReplayTx(ctx, tx, userID, meta, &saved); err != nil || done {
			acc = saved.Account
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO accounts(id,user_id,name,mode,initial_currency,rule_profile,rule_version,version,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, acc.ID, userID, acc.Name, mode, initial.Currency, acc.RuleProfile, acc.RuleVersion, 1, fmtTime(now), fmtTime(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO cash_balances(account_id,currency,amount,updated_at) VALUES(?,?,?,?)`,
			acc.ID, initial.Currency, decs(initial.Amount.Round(initial.Currency.Scale())), fmtTime(now)); err != nil {
			return err
		}
		initialJPY, err := s.fundingJPYTx(ctx, tx, initial.Currency, initial.Amount.Round(initial.Currency.Scale()))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO account_performance(account_id,cumulative_factor,base_equity_jpy,initial_deposit_jpy,updated_at)
			VALUES(?, '1', ?, ?, ?)`, acc.ID, initialJPY.String(), initialJPY.String(), fmtTime(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,account_id,kind,currency,amount,amount_jpy,ref_type,ref_id,memo,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, NewID("led"), acc.ID, "INITIAL_DEPOSIT", initial.Currency, decs(initial.Amount), initialJPY.String(), "account", acc.ID, "initial virtual funds", fmtTime(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO margin_states(account_id,call_status,negative_equity_jpy,updated_at) VALUES(?,'NONE','0',?)`, acc.ID, fmtTime(now)); err != nil {
			return err
		}
		return s.SaveReceiptTx(ctx, tx, userID, meta, 201, map[string]any{"account": acc})
	})
	return acc, err
}

func (s *Store) ListAccounts(ctx context.Context, userID string) ([]Account, error) {
	return listAccounts(ctx, s.DB, userID)
}

func (s *Store) ListAccountsTx(ctx context.Context, tx *sql.Tx, userID string) ([]Account, error) {
	return listAccounts(ctx, tx, userID)
}

func listAccounts(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, userID string) ([]Account, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,user_id,name,mode,initial_currency,rule_profile,rule_version,version,created_at,updated_at
		FROM accounts WHERE user_id=? ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var created, updated timeColumn
		if err := rows.Scan(&a.ID, &a.UserID, &a.Name, &a.Mode, &a.InitialCurrency, &a.RuleProfile, &a.RuleVersion, &a.Version, &created, &updated); err != nil {
			return nil, err
		}
		a.CreatedAt, a.UpdatedAt = parseTime(created), parseTime(updated)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AccountOwned(ctx context.Context, userID, accountID string) (Account, error) {
	return s.accountOwned(ctx, s.DB, userID, accountID)
}

func (s *Store) AccountOwnedTx(ctx context.Context, tx *sql.Tx, userID, accountID string) (Account, error) {
	return s.accountOwned(ctx, tx, userID, accountID)
}

func (s *Store) accountOwned(ctx context.Context, q querier, userID, accountID string) (Account, error) {
	var a Account
	var created, updated timeColumn
	err := q.QueryRowContext(ctx, `SELECT id,user_id,name,mode,initial_currency,rule_profile,rule_version,version,created_at,updated_at
		FROM accounts WHERE id=? AND user_id=?`, accountID, userID).
		Scan(&a.ID, &a.UserID, &a.Name, &a.Mode, &a.InitialCurrency, &a.RuleProfile, &a.RuleVersion, &a.Version, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	a.CreatedAt, a.UpdatedAt = parseTime(created), parseTime(updated)
	return a, err
}

func (s *Store) RenameAccount(ctx context.Context, userID, accountID, name string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE accounts SET name=?, updated_at=?, version=version+1 WHERE id=? AND user_id=?`, name, s.nowString(), accountID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAccountMode records the rule version effective for new orders. Existing
// orders keep their stored mode/rule version until they settle or are cancelled.
func (s *Store) SetAccountMode(ctx context.Context, userID, accountID string, mode rules.Mode) (Account, error) {
	if !mode.Valid() {
		return Account{}, Err("VALIDATION", "mode must be EASY or FULL", 400)
	}
	now := s.now()
	var acc Account
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var oldMode string
		var updated, created timeColumn
		err := tx.QueryRowContext(ctx, `SELECT id,user_id,name,mode,initial_currency,rule_profile,rule_version,version,created_at,updated_at
			FROM accounts WHERE id=? AND user_id=?`, accountID, userID).
			Scan(&acc.ID, &acc.UserID, &acc.Name, &oldMode, &acc.InitialCurrency, &acc.RuleProfile, &acc.RuleVersion, &acc.Version, &created, &updated)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if oldMode == string(mode) {
			acc.Mode, acc.CreatedAt, acc.UpdatedAt = mode, parseTime(created), parseTime(updated)
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET mode=?, rule_profile=?, rule_version=?, version=version+1, updated_at=? WHERE id=?`,
			mode, s.Rules.ID, s.Rules.Version, fmtTime(now), accountID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO account_mode_history(id,account_id,from_mode,to_mode,rule_profile,rule_version,effective_at,created_at)
			VALUES(?,?,?,?,?,?,?,?)`, NewID("mode"), accountID, oldMode, mode, s.Rules.ID, s.Rules.Version, fmtTime(now), fmtTime(now)); err != nil {
			return err
		}
		acc.Mode, acc.RuleProfile, acc.RuleVersion, acc.Version, acc.CreatedAt, acc.UpdatedAt = mode, s.Rules.ID, s.Rules.Version, acc.Version+1, parseTime(created), now
		return nil
	})
	return acc, err
}

func (s *Store) AccountModesTx(ctx context.Context, tx *sql.Tx, accountID string) ([]map[string]any, error) {
	return s.accountModes(ctx, tx, accountID)
}

func (s *Store) accountModes(ctx context.Context, q querier, accountID string) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, `SELECT from_mode,to_mode,rule_profile,rule_version,effective_at FROM account_mode_history WHERE account_id=? ORDER BY effective_at`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var f, t, rp, rv, at string
		if err := rows.Scan(&f, &t, &rp, &rv, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"from": f, "to": t, "ruleProfile": rp, "ruleVersion": rv, "effectiveAt": at})
	}
	return out, rows.Err()
}

func (s *Store) BumpAccountVersion(ctx context.Context, tx *sql.Tx, accountID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE accounts SET version=version+1, updated_at=? WHERE id=?`, fmtTime(s.now()), accountID)
	return err
}
