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

type CashBalance struct {
	Currency money.Currency  `json:"currency"`
	Amount   decimal.Decimal `json:"-"`
	AmountS  string          `json:"amount"`
}

type Holding struct {
	ID                   string          `json:"id"`
	AccountID            string          `json:"accountId"`
	InstrumentID         string          `json:"instrumentId"`
	Symbol               string          `json:"symbol"`
	Name                 string          `json:"name"`
	Market               rules.Market    `json:"market"`
	Currency             money.Currency  `json:"currency"`
	Quantity             decimal.Decimal `json:"-"`
	QuantityS            string          `json:"quantity"`
	AvgCost              decimal.Decimal `json:"-"`
	AvgCostS             string          `json:"avgCost"`
	CostBasisNative      decimal.Decimal `json:"-"`
	CostBasisNativeS     string          `json:"costBasisNative"`
	TransferredValueJPY  decimal.Decimal `json:"-"`
	TransferredValueJPYS string          `json:"transferredValueJpy"`
	TransferredQuantity  decimal.Decimal `json:"-"`
	TransferredQuantityS string          `json:"transferredQuantity"`
	TransferCount        int             `json:"transferCount"`
	OpenedAt             time.Time       `json:"openedAt"`
	UpdatedAt            time.Time       `json:"updatedAt"`
}

type MarginPosition struct {
	ID                   string          `json:"id"`
	AccountID            string          `json:"accountId"`
	InstrumentID         string          `json:"instrumentId"`
	Symbol               string          `json:"symbol"`
	Name                 string          `json:"name"`
	Market               rules.Market    `json:"market"`
	Currency             money.Currency  `json:"currency"`
	Side                 string          `json:"side"`
	Quantity             decimal.Decimal `json:"-"`
	QuantityS            string          `json:"quantity"`
	EntryPrice           decimal.Decimal `json:"-"`
	EntryPriceS          string          `json:"entryPrice"`
	FXRateOpen           decimal.Decimal `json:"-"`
	FXRateOpenS          string          `json:"fxRateOpen"`
	DepositJPY           decimal.Decimal `json:"-"`
	DepositJPYS          string          `json:"depositJpy"`
	AccruedInterestJPY   decimal.Decimal `json:"-"`
	AccruedInterestJPYS  string          `json:"accruedInterestJpy"`
	AccruedBorrowJPY     decimal.Decimal `json:"-"`
	AccruedBorrowJPYS    string          `json:"accruedBorrowJpy"`
	RealizedPNLJPY       decimal.Decimal `json:"-"`
	RealizedPNLJPYS      string          `json:"realizedPnlJpy"`
	TransferredValueJPY  decimal.Decimal `json:"-"`
	TransferredValueJPYS string          `json:"transferredValueJpy"`
	TransferCount        int             `json:"transferCount"`
	Status               string          `json:"status"`
	OpenedAt             time.Time       `json:"openedAt"`
	OriginalOpenedAt     time.Time       `json:"originalOpenedAt"`
	ClosedAt             *time.Time      `json:"closedAt,omitempty"`
	ClosePrice           decimal.Decimal `json:"-"`
	ClosePriceS          string          `json:"closePrice,omitempty"`
	CloseFX              decimal.Decimal `json:"-"`
	CloseReason          string          `json:"closeReason,omitempty"`
	RuleProfile          string          `json:"ruleProfile"`
	RuleVersion          string          `json:"ruleVersion"`
}

type Performance struct {
	AccountID          string          `json:"accountId"`
	CumulativeFactor   decimal.Decimal `json:"-"`
	CumulativeFactorS  string          `json:"cumulativeFactor"`
	BaseEquityJPY      decimal.Decimal `json:"-"`
	BaseEquityJPYS     string          `json:"baseEquityJpy"`
	InitialDepositJPY  decimal.Decimal `json:"-"`
	InitialDepositJPYS string          `json:"initialDepositJpy"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

type MarginState struct {
	AccountID          string          `json:"accountId"`
	CallStatus         string          `json:"callStatus"`
	CallDeadline       *time.Time      `json:"callDeadline,omitempty"`
	CallReason         string          `json:"callReason"`
	CallMarket         string          `json:"callMarket"`
	NegativeEquityJPY  decimal.Decimal `json:"-"`
	NegativeEquityJPYS string          `json:"negativeEquityJpy"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

func (s *Store) CreateAccount(ctx context.Context, userID, name string, mode rules.Mode, initial money.Money) (Account, error) {
	return s.CreateAccountWithKey(ctx, userID, name, mode, initial, nil)
}

// CreateAccountWithKey opens the account and saves its receipt in one
// transaction, so a resent request returns the first account, not a second one.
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
		if meta != nil {
			rec, ok, err := s.IdempotencyTx(ctx, tx, userID, meta.Key)
			if err != nil {
				return err
			}
			if ok {
				if rec.RequestHash != meta.Hash {
					return Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)
				}
				var saved struct {
					Account Account `json:"account"`
				}
				if err := unmarshalJSON(rec.ResponseBody, &saved); err != nil {
					return err
				}
				acc = saved.Account
				return nil
			}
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
		if meta == nil {
			return nil
		}
		return s.SaveIdempotencyTx(ctx, tx, userID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, mustJSON(map[string]any{"account": acc}))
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

func (s *Store) DepositReceipt(ctx context.Context, userID, accountID string, amount money.Money) ([]byte, error) {
	var body []byte
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		acc, err := s.DepositTx(ctx, tx, userID, accountID, amount)
		if err != nil {
			return err
		}
		body, err = s.depositFinalizeTx(ctx, tx, acc, amount)
		return err
	})
	return body, err
}

func (s *Store) DepositIdem(ctx context.Context, userID, accountID string, amount money.Money, key, hash, method, path string) (Account, bool, error) {
	var acc Account
	replay := false
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if rec, ok, err := s.IdempotencyTx(ctx, tx, userID, key); err != nil {
			return err
		} else if ok {
			if rec.RequestHash != hash {
				return Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)
			}
			var direct Account
			if err := unmarshalJSON(rec.ResponseBody, &direct); err == nil && direct.ID != "" {
				acc = direct
			} else {
				var body struct {
					Account Account `json:"account"`
				}
				if err := unmarshalJSON(rec.ResponseBody, &body); err != nil {
					return err
				}
				acc = body.Account
			}
			replay = true
			return nil
		}
		var err error
		acc, err = s.DepositTx(ctx, tx, userID, accountID, amount)
		if err != nil {
			return err
		}
		var body []byte
		body, err = s.depositFinalizeTx(ctx, tx, acc, amount)
		if err != nil {
			return err
		}
		return s.SaveIdempotencyTx(ctx, tx, userID, key, method, path, hash, 200, string(body))
	})
	return acc, replay, err
}

type marginFlowFact struct {
	Before, After, Price, FX, CashBaked decimal.Decimal
}

type spotFlowFact struct {
	BeforeQty, AfterQty, Price, FX, SplitFactor decimal.Decimal
	MovementSeq                                 int64
}

func (s *Store) rememberMarginOwnerTx(ctx context.Context, tx *sql.Tx, origin, accountID string) error {
	if origin == "" || accountID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		VALUES(?,?,?)`, origin, accountID, fmtTime(s.now()))
	return err
}

// marginFlowFactsTx snapshots the recorded margin equity of every origin that
// has ever appeared in the account, including origins already closed before
// the flow. A closed origin contributes zero margin equity but may carry an
// applied cash restatement; that cash basis is stored separately so later
// corporate actions can correct the flow boundary without double-applying.
func (s *Store) marginFlowFactsTx(ctx context.Context, tx *sql.Tx, accountID string) (map[string]marginFlowFact, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(NULLIF(p.origin_position_id,''),p.id),p.currency,p.side,p.status,p.quantity,
		p.entry_price,p.deposit_jpy,p.accrued_interest_jpy,p.accrued_borrow_jpy,COALESCE(q.price,'')
		FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
		WHERE p.account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	out := map[string]marginFlowFact{}
	for rows.Next() {
		var origin, ccy, side, status string
		var qty, entry, dep, ai, ab, price decColumn
		if err := rows.Scan(&origin, &ccy, &side, &status, &qty, &entry, &dep, &ai, &ab, &price); err != nil {
			rows.Close()
			return nil, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		if err := s.rememberMarginOwnerTx(ctx, tx, origin, accountID); err != nil {
			rows.Close()
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			// No value can be stated, so none is recorded as a fact.
			continue
		}
		f := out[origin]
		if status == "OPEN" && dec(qty).IsPositive() {
			d := dec(qty).Mul(p.Sub(dec(entry)))
			if side == "SHORT" {
				d = dec(qty).Mul(dec(entry).Sub(p))
			}
			rate := decimal.NewFromInt(1)
			if ccy == string(money.USD) {
				rate = fx
				d = d.Mul(fx)
			}
			equity := dec(dep).Sub(dec(ai)).Sub(dec(ab)).Add(d)
			f.Before = f.Before.Add(equity)
			f.After = f.After.Add(equity)
			f.Price, f.FX = p, rate
		} else if !f.Price.IsPositive() {
			f.Price = p
			if ccy == string(money.USD) {
				f.FX = fx
			} else {
				f.FX = decimal.NewFromInt(1)
			}
		}
		out[origin] = f
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	restRows, err := tx.QueryContext(ctx, `SELECT origin_position_id,cash_delta_jpy FROM corporate_action_account_restatements WHERE account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	for restRows.Next() {
		var origin string
		var delta decColumn
		if err := restRows.Scan(&origin, &delta); err != nil {
			restRows.Close()
			return nil, err
		}
		f := out[origin]
		f.CashBaked = f.CashBaked.Add(dec(delta))
		out[origin] = f
	}
	if err := closeRows(restRows); err != nil {
		return nil, err
	}
	ownerRows, err := tx.QueryContext(ctx, `SELECT origin_position_id FROM margin_origin_accounts WHERE account_id=?
		UNION SELECT origin_position_id FROM performance_flow_margin_facts WHERE account_id=?`, accountID, accountID)
	if err != nil {
		return nil, err
	}
	owners := []string{}
	for ownerRows.Next() {
		var origin string
		if err := ownerRows.Scan(&origin); err != nil {
			ownerRows.Close()
			return nil, err
		}
		owners = append(owners, origin)
	}
	if err := closeRows(ownerRows); err != nil {
		return nil, err
	}
	for _, origin := range owners {
		if _, exists := out[origin]; exists {
			continue
		}
		var ccy, side string
		var price, entry decColumn
		err := tx.QueryRowContext(ctx, `SELECT p.currency,p.side,p.entry_price,COALESCE(q.price,'')
			FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
			WHERE COALESCE(NULLIF(p.origin_position_id,''),p.id)=?
			ORDER BY p.original_opened_at DESC,p.id LIMIT 1`, origin).Scan(&ccy, &side, &entry, &price)
		if err == sql.ErrNoRows {
			var fx decColumn
			if err := tx.QueryRowContext(ctx, `SELECT price,fx_rate FROM performance_flow_margin_facts
				WHERE origin_position_id=? AND account_id=? ORDER BY rowid DESC LIMIT 1`, origin, accountID).Scan(&price, &fx); err == nil {
				out[origin] = marginFlowFact{Price: dec(price), FX: dec(fx)}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			continue
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		rate := decimal.NewFromInt(1)
		if ccy == string(money.USD) {
			rate = fx
		}
		f := out[origin]
		f.Price, f.FX = p, rate
		out[origin] = f
	}
	return out, nil
}

// spotFlowFactsTx records the quantity and valuation basis of every spot
// holding at a flow boundary. split_factor is the already-applied split factor
// at recording time; later replay multiplies only the quantity that existed at
// the boundary, never a post-event sale/transfer unit.
func (s *Store) spotFlowFactsTx(ctx context.Context, tx *sql.Tx, accountID string) (map[string]spotFlowFact, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.currency,COALESCE(h.quantity,'0'),COALESCE(h.avg_cost,'0'),COALESCE(q.price,''),
		COALESCE((SELECT m.avg_cost_after FROM holding_movements m WHERE m.account_id=? AND m.instrument_id=i.id ORDER BY m.rowid DESC LIMIT 1),'0'),
		COALESCE((SELECT MAX(m.rowid) FROM holding_movements m WHERE m.account_id=? AND m.instrument_id=i.id),0)
		FROM instruments i
		LEFT JOIN holdings h ON h.account_id=? AND h.instrument_id=i.id
		LEFT JOIN quotes q ON q.instrument_id=i.id
		WHERE i.id IN (SELECT instrument_id FROM holding_movements WHERE account_id=?
			UNION SELECT instrument_id FROM holdings WHERE account_id=?)
		ORDER BY i.id`, accountID, accountID, accountID, accountID, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]spotFlowFact{}
	for rows.Next() {
		var instrument, ccy string
		var price, avg, lastAvg, qty decColumn
		var seq int64
		if err := rows.Scan(&instrument, &ccy, &qty, &avg, &price, &lastAvg, &seq); err != nil {
			return nil, err
		}
		if ccy == string(money.USD) && !fxKnown {
			continue
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(avg)
		}
		if !p.IsPositive() {
			p = dec(lastAvg)
		}
		rate := decimal.NewFromInt(1)
		if ccy == string(money.USD) {
			rate = fx
		}
		factor, err := s.spotSplitFactorTx(ctx, tx, instrument, s.now(), true)
		if err != nil {
			return nil, err
		}
		q := dec(qty)
		out[instrument] = spotFlowFact{BeforeQty: q, AfterQty: q, Price: p, FX: rate, SplitFactor: factor, MovementSeq: seq}
	}
	return out, rows.Err()
}

func (s *Store) applyFlowTxRef(ctx context.Context, tx *sql.Tx, accountID string, before AccountEquity, flow decimal.Decimal, after AccountEquity, kind, refID string) error {
	marginFacts, err := s.marginFlowFactsTx(ctx, tx, accountID)
	if err != nil {
		return err
	}
	spotFacts, err := s.spotFlowFactsTx(ctx, tx, accountID)
	if err != nil {
		return err
	}
	return s.applyFlowTxRefFacts(ctx, tx, accountID, before, flow, after, kind, refID, marginFacts, spotFacts)
}

func (s *Store) applyFlowTxRefFacts(ctx context.Context, tx *sql.Tx, accountID string, before AccountEquity, flow decimal.Decimal, after AccountEquity,
	kind, refID string, facts map[string]marginFlowFact, spotFacts map[string]spotFlowFact) error {
	var factor, base decColumn
	err := tx.QueryRowContext(ctx, `SELECT cumulative_factor,base_equity_jpy FROM account_performance WHERE account_id=?`, accountID).Scan(&factor, &base)
	if err != nil {
		return err
	}
	beforeJPY, afterJPY := before.JPY, after.JPY
	if !before.Known || !after.Known {
		// The dollars in this account cannot be valued now. The boundary keeps the
		// last known value plus the flow, so the return neither gains nor loses
		// here and the change since then is counted at the next boundary.
		beforeJPY = dec(base)
		afterJPY = beforeJPY.Add(flow)
	}
	newFactor, newBase := portfolioApply(dec(factor), dec(base), beforeJPY, afterJPY)
	_, err = tx.ExecContext(ctx, `UPDATE account_performance SET cumulative_factor=?,base_equity_jpy=?,updated_at=? WHERE account_id=?`,
		decs(newFactor), decs(newBase), fmtTime(s.now()), accountID)
	if err != nil {
		return err
	}
	baked := decimal.Zero
	arows, err := tx.QueryContext(ctx, `SELECT after_delta_jpy FROM performance_flow_adjustments WHERE account_id=?`, accountID)
	if err != nil {
		return err
	}
	for arows.Next() {
		var v decColumn
		if err := arows.Scan(&v); err != nil {
			arows.Close()
			return err
		}
		baked = baked.Add(dec(v))
	}
	if err := closeRows(arows); err != nil {
		return err
	}
	eventID := NewID("pfe")
	eventSeq, err := s.NextAuditSeqTx(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO performance_flow_events(id,account_id,kind,ref_id,before_jpy,flow_jpy,after_jpy,applied_adjustment_jpy,operation_seq,occurred_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		eventID, accountID, kind, refID, beforeJPY.String(), flow.String(), afterJPY.String(), baked.String(), eventSeq, fmtTime(s.now())); err != nil {
		return err
	}
	for origin, f := range facts {
		if f.Price.IsZero() && f.CashBaked.IsZero() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO performance_flow_margin_facts(event_id,account_id,origin_position_id,before_jpy,after_jpy,price,fx_rate,cash_baked_jpy)
			VALUES(?,?,?,?,?,?,?,?)`, eventID, accountID, origin, f.Before.String(), f.After.String(), f.Price.String(), f.FX.String(), f.CashBaked.String()); err != nil {
			return err
		}
	}
	for instrument, f := range spotFacts {
		if f.Price.IsZero() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO performance_flow_spot_facts(event_id,account_id,instrument_id,before_qty,after_qty,price,fx_rate,split_factor,movement_seq)
			VALUES(?,?,?,?,?,?,?,?,?)`, eventID, accountID, instrument, f.BeforeQty.String(), f.AfterQty.String(),
			f.Price.String(), f.FX.String(), f.SplitFactor.String(), f.MovementSeq); err != nil {
			return err
		}
	}
	return nil
}

// rebuildPerformanceTx replays recorded cash-flow boundaries with all current
// canonical flow adjustments. Trades/prices between boundaries are reflected
// in the recorded before/after values; they are never reset.
func (s *Store) rebuildPerformanceTx(ctx context.Context, tx *sql.Tx, accountID string) error {
	initial := decimal.Zero
	var initialStr decColumn
	if err := tx.QueryRowContext(ctx, `SELECT initial_deposit_jpy FROM account_performance WHERE account_id=?`, accountID).Scan(&initialStr); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	initial = dec(initialStr)
	factor, base := decimal.NewFromInt(1), initial
	var eventCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_flow_events WHERE account_id=?`, accountID).Scan(&eventCount); err != nil {
		return err
	}
	if eventCount == 0 {
		// Never reset a legacy chain that predates recorded flow facts.
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,before_jpy,flow_jpy,after_jpy FROM performance_flow_events WHERE account_id=? ORDER BY occurred_at,rowid`, accountID)
	if err != nil {
		return err
	}
	type ev struct {
		id                  string
		before, flow, after decColumn
	}
	evs := []ev{}
	for rows.Next() {
		var e ev
		if err := rows.Scan(&e.id, &e.before, &e.flow, &e.after); err != nil {
			rows.Close()
			return err
		}
		evs = append(evs, e)
	}
	if err := closeRows(rows); err != nil {
		return err
	}
	for _, e := range evs {
		beforeDelta, afterDelta := decimal.Zero, decimal.Zero
		arows, err := tx.QueryContext(ctx, `SELECT before_delta_jpy,after_delta_jpy FROM performance_flow_adjustments WHERE event_id=? AND account_id=?`, e.id, accountID)
		if err != nil {
			return err
		}
		for arows.Next() {
			var bv, av decColumn
			if err := arows.Scan(&bv, &av); err != nil {
				arows.Close()
				return err
			}
			beforeDelta = beforeDelta.Add(dec(bv))
			afterDelta = afterDelta.Add(dec(av))
		}
		if err := closeRows(arows); err != nil {
			return err
		}
		before := dec(e.before).Add(beforeDelta)
		after := dec(e.after).Add(afterDelta)
		if base.IsPositive() && before.IsPositive() {
			factor = factor.Mul(before.Div(base))
		}
		if after.IsPositive() {
			base = after
		} else {
			base = decimal.Zero
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_performance SET cumulative_factor=?,base_equity_jpy=?,updated_at=? WHERE account_id=?`,
		factor.String(), base.String(), fmtTime(s.now()), accountID)
	return err
}

func portfolioApply(factor, base, before, after decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	if base.IsPositive() && before.IsPositive() {
		factor = factor.Mul(before.Div(base))
	}
	if after.IsPositive() {
		return factor, after
	}
	return factor, decimal.Zero
}

func (s *Store) Holdings(ctx context.Context, accountID string) ([]Holding, error) {
	return s.holdings(ctx, s.DB, accountID)
}

func (s *Store) HoldingsTx(ctx context.Context, tx *sql.Tx, accountID string) ([]Holding, error) {
	return s.holdings(ctx, tx, accountID)
}

func (s *Store) holdings(ctx context.Context, q querier, accountID string) ([]Holding, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,account_id,instrument_id,symbol,name,market,currency,quantity,avg_cost,cost_basis_native,
		transferred_value_jpy,transferred_quantity,transfer_count,opened_at,updated_at FROM holdings WHERE account_id=? AND quantity<>'0' ORDER BY symbol`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Holding{}
	for rows.Next() {
		var h Holding
		var qty, avg, basis, tv, tq decColumn
		var opened, updated timeColumn
		if err := rows.Scan(&h.ID, &h.AccountID, &h.InstrumentID, &h.Symbol, &h.Name, &h.Market, &h.Currency, &qty, &avg, &basis, &tv, &tq, &h.TransferCount, &opened, &updated); err != nil {
			return nil, err
		}
		h.Quantity, h.AvgCost, h.CostBasisNative, h.TransferredValueJPY = dec(qty), dec(avg), dec(basis), dec(tv)
		h.QuantityS, h.AvgCostS, h.CostBasisNativeS, h.TransferredValueJPYS = qty.text, avg.text, basis.text, tv.text
		h.TransferredQuantity, h.TransferredQuantityS = dec(tq), tq.text
		h.OpenedAt, h.UpdatedAt = parseTime(opened), parseTime(updated)
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) MarginPositions(ctx context.Context, accountID string, includeClosed bool) ([]MarginPosition, error) {
	return s.marginPositions(ctx, s.DB, accountID, includeClosed)
}

// MarginPositionsTx lists the open positions of an account.
func (s *Store) MarginPositionsTx(ctx context.Context, tx *sql.Tx, accountID string) ([]MarginPosition, error) {
	return s.marginPositions(ctx, tx, accountID, false)
}

func (s *Store) marginPositions(ctx context.Context, q querier, accountID string, includeClosed bool) ([]MarginPosition, error) {
	query := `SELECT ` + marginPositionCols + ` FROM margin_positions WHERE account_id=?`
	if !includeClosed {
		query += ` AND status='OPEN'`
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY original_opened_at,id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MarginPosition{}
	for rows.Next() {
		p, err := scanMarginPosition(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const marginPositionCols = `id,account_id,instrument_id,symbol,name,market,currency,side,quantity,entry_price,fx_rate_open,deposit_jpy,
	accrued_interest_jpy,accrued_borrow_jpy,realized_pnl_jpy,transferred_value_jpy,transfer_count,status,opened_at,original_opened_at,
	closed_at,close_price,close_fx,close_reason,rule_profile,rule_version`

func scanMarginPosition(row interface{ Scan(...any) error }) (MarginPosition, error) {
	var p MarginPosition
	var qty, entry, fx, dep, ai, ab, rp, tv decColumn
	var opened, original timeColumn
	var closed timeColumn
	var closePrice, closeFX decColumn
	if err := row.Scan(&p.ID, &p.AccountID, &p.InstrumentID, &p.Symbol, &p.Name, &p.Market, &p.Currency, &p.Side, &qty, &entry, &fx, &dep,
		&ai, &ab, &rp, &tv, &p.TransferCount, &p.Status, &opened, &original, &closed, &closePrice, &closeFX, &p.CloseReason, &p.RuleProfile, &p.RuleVersion); err != nil {
		return MarginPosition{}, err
	}
	p.Quantity, p.EntryPrice, p.FXRateOpen, p.DepositJPY = dec(qty), dec(entry), dec(fx), dec(dep)
	p.AccruedInterestJPY, p.AccruedBorrowJPY, p.RealizedPNLJPY, p.TransferredValueJPY = dec(ai), dec(ab), dec(rp), dec(tv)
	p.QuantityS, p.EntryPriceS, p.FXRateOpenS, p.DepositJPYS = qty.text, entry.text, fx.text, dep.text
	p.AccruedInterestJPYS, p.AccruedBorrowJPYS, p.RealizedPNLJPYS, p.TransferredValueJPYS = ai.text, ab.text, rp.text, tv.text
	p.OpenedAt, p.OriginalOpenedAt = parseTime(opened), parseTime(original)
	p.ClosePrice, p.ClosePriceS, p.CloseFX = dec(closePrice), closePrice.text, dec(closeFX)
	p.ClosedAt = closed.ptr()
	return p, nil
}

// AccountEquity is an account's total assets in JPY.
type AccountEquity struct {
	JPY decimal.Decimal
	// Known is false when the account holds dollars and no USD/JPY rate exists
	// yet. JPY then covers only the yen part and must not decide anything.
	Known bool
}

// EquityTx computes total account assets in JPY: cash + spot market value +
// margin equity. Missing quotes fall back to cost basis.
func (s *Store) EquityTx(ctx context.Context, tx *sql.Tx, accountID string) (AccountEquity, error) {
	fx, fxKnown, err := s.valuationFXTx(ctx, tx)
	if err != nil {
		return AccountEquity{}, err
	}
	total := decimal.Zero
	known := true
	add := func(ccy string, native decimal.Decimal) {
		if ccy == string(money.USD) {
			known = known && (fxKnown || native.IsZero())
			native = native.Mul(fx)
		}
		total = total.Add(native)
	}
	rows, err := tx.QueryContext(ctx, `SELECT currency,amount FROM cash_balances WHERE account_id=?`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy string
		var amt decColumn
		if err := rows.Scan(&ccy, &amt); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		add(ccy, dec(amt))
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT h.currency,h.quantity,COALESCE(q.price,''),h.avg_cost FROM holdings h
		LEFT JOIN quotes q ON q.instrument_id=h.instrument_id WHERE h.account_id=? AND h.quantity<>'0'`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy string
		var price, avg, qty decColumn
		if err := rows.Scan(&ccy, &qty, &price, &avg); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(avg)
		}
		add(ccy, dec(qty).Mul(p))
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT p.currency,p.side,p.quantity,p.entry_price,p.deposit_jpy,p.accrued_interest_jpy,p.accrued_borrow_jpy,
		COALESCE(q.price,'') FROM margin_positions p LEFT JOIN quotes q ON q.instrument_id=p.instrument_id
		WHERE p.account_id=? AND p.status='OPEN'`, accountID)
	if err != nil {
		return AccountEquity{}, err
	}
	for rows.Next() {
		var ccy, side string
		var price, dep, ai, ab, qty, entry decColumn
		if err := rows.Scan(&ccy, &side, &qty, &entry, &dep, &ai, &ab, &price); err != nil {
			rows.Close()
			return AccountEquity{}, err
		}
		p := dec(price)
		if !p.IsPositive() {
			p = dec(entry)
		}
		eq := dec(dep).Sub(dec(ai)).Sub(dec(ab))
		d := dec(qty).Mul(p.Sub(dec(entry)))
		if side == "SHORT" {
			d = dec(qty).Mul(dec(entry).Sub(p))
		}
		add(ccy, d)
		total = total.Add(eq)
	}
	if err := closeRows(rows); err != nil {
		return AccountEquity{}, err
	}
	return AccountEquity{JPY: total.Round(0), Known: known}, nil
}

func (s *Store) Equity(ctx context.Context, accountID string) (AccountEquity, error) {
	var out AccountEquity
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		out, e = s.EquityTx(ctx, tx, accountID)
		return e
	})
	return out, err
}

// valuationFXTx returns the USD/JPY rate for valuing an account, and false when
// none is known yet. Callers decide what an unknown rate means for them: a
// stand-in such as 1 would turn dollars into yen. Postings use FXRateTx.
func (s *Store) valuationFXTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, bool, error) {
	rate, _, err := s.latestFX(ctx, tx)
	if FXUnavailable(err) {
		return decimal.Zero, false, nil
	}
	return rate, err == nil, err
}

func (s *Store) fundingJPYTx(ctx context.Context, tx *sql.Tx, currency money.Currency, amount decimal.Decimal) (decimal.Decimal, error) {
	if currency != money.USD || amount.IsZero() {
		return amount.Round(0), nil
	}
	fx, err := s.FXRateTx(ctx, tx)
	if err != nil {
		return decimal.Zero, err
	}
	return amount.Mul(fx).Round(0), nil
}

func (s *Store) LatestFX(ctx context.Context) (decimal.Decimal, time.Time, error) {
	return s.latestFX(ctx, s.DB)
}

func (s *Store) LatestFXTx(ctx context.Context, tx *sql.Tx) (decimal.Decimal, time.Time, error) {
	return s.latestFX(ctx, tx)
}

// latestFX is the only reader of the USD/JPY rate. No usable rate is always the
// FX_UNAVAILABLE error, never a number a caller could calculate with.
func (s *Store) latestFX(ctx context.Context, q querier) (decimal.Decimal, time.Time, error) {
	var p decColumn
	var t timeColumn
	err := q.QueryRowContext(ctx, `SELECT price,market_time FROM quotes WHERE instrument_id='FX:USDJPY'`).Scan(&p, &t)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, time.Time{}, err
	}
	rate := dec(p)
	if !rate.IsPositive() {
		return decimal.Zero, time.Time{}, Err(fxUnavailable, "為替レートをまだ取得できていません。しばらくしてからやり直してください", 503)
	}
	return rate, parseTime(t), nil
}

const fxUnavailable = "FX_UNAVAILABLE"

// FXUnavailable reports whether err means that no USD/JPY rate is known yet,
// as opposed to a failure to read it.
func FXUnavailable(err error) bool {
	var app *AppError
	return errors.As(err, &app) && app.Code == fxUnavailable
}

func (s *Store) SetFX(ctx context.Context, rate decimal.Decimal, marketTime, source string) error {
	if !rate.IsPositive() {
		return errors.New("invalid FX rate")
	}
	now := s.now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,previous_close,currency,market_time,provider_time,received_at,source,price_basis,market_state,raw_json)
		VALUES('FX:USDJPY',?, '0','JPY',?,?,?,?, 'TRADED','OPEN', '{}')
		ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,market_time=excluded.market_time,provider_time=excluded.provider_time,
		received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,market_state='OPEN',stale=0`,
		rate.String(), marketTime, marketTime, fmtTime(now), source)
	return err
}

// SetFXOrdered applies the same source-event ordering as equity quotes. A
// future timestamp or an older provider event cannot overwrite the latest FX
// quote used by valuation and settlement.
func (s *Store) SetFXOrdered(ctx context.Context, rate decimal.Decimal, marketTime, source string) (bool, error) {
	if !rate.IsPositive() {
		return false, errors.New("invalid FX rate")
	}
	mt, err := time.Parse(time.RFC3339Nano, marketTime)
	if err != nil {
		return false, err
	}
	now := s.now()
	future := now.Add(MaxQuoteClockSkew)
	if mt.After(future) {
		return false, nil
	}
	stale := FXQuoteStale(now, mt)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO quotes(instrument_id,price,previous_close,currency,market_time,provider_time,received_at,source,price_basis,market_state,stale,raw_json)
		VALUES('FX:USDJPY',?, '0','JPY',?,?,?,?, 'TRADED','OPEN',?, '{}')
		ON CONFLICT(instrument_id) DO UPDATE SET price=excluded.price,market_time=excluded.market_time,provider_time=excluded.provider_time,
		received_at=excluded.received_at,source=excluded.source,price_basis=excluded.price_basis,market_state='OPEN',stale=excluded.stale
		WHERE julianday(excluded.market_time) >= julianday(quotes.market_time) OR julianday(quotes.market_time)>julianday(?)`,
		rate.String(), marketTime, marketTime, fmtTime(now), source, boolInt(stale), fmtTime(future))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func FXQuoteStale(now, marketTime time.Time) bool {
	return now.Sub(marketTime) > 15*time.Minute
}

// AddMarginCall sets a call deadline only on first breach, preserving an
// existing deadline and its liability history.
func (s *Store) AddMarginCall(ctx context.Context, accountID, reason, market string, deadline time.Time) error {
	now := fmtTime(s.now())
	_, err := s.DB.ExecContext(ctx, `UPDATE margin_states SET call_status='CALL',call_deadline=?,call_reason=?,call_market=?,updated_at=?
		WHERE account_id=? AND (call_status<>'CALL' OR call_deadline IS NULL)`, fmtTime(deadline), reason, market, now, accountID)
	return err
}

// MarkForcedPending records that a forced liquidation already executed at
// least one eligible position but still has positions deferred (for example a
// market that is closed). The account-level call remains in force until all
// positions are gone; a later maintenance run must resume the forced close.
func (s *Store) MarkForcedPendingTx(ctx context.Context, tx *sql.Tx, accountID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE margin_states SET call_status='CALL',call_reason='FORCED_PENDING',updated_at=? WHERE account_id=?`, fmtTime(s.now()), accountID)
	return err
}

func (s *Store) ClearMarginCall(ctx context.Context, accountID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE margin_states SET call_status='NONE',call_deadline=NULL,call_reason='',call_market='',updated_at=? WHERE account_id=?`,
		s.nowString(), accountID)
	return err
}

func (s *Store) SetNegativeEquity(ctx context.Context, accountID string, amount decimal.Decimal) error {
	return s.setNegativeEquity(ctx, s.DB, accountID, amount)
}

func (s *Store) SetNegativeEquityTx(ctx context.Context, tx *sql.Tx, accountID string, amount decimal.Decimal) error {
	return s.setNegativeEquity(ctx, tx, accountID, amount)
}

func (s *Store) setNegativeEquity(ctx context.Context, q querier, accountID string, amount decimal.Decimal) error {
	_, err := q.ExecContext(ctx, `UPDATE margin_states SET negative_equity_jpy=?,updated_at=? WHERE account_id=?`,
		decs(amount.Round(0)), fmtTime(s.now()), accountID)
	return err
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

// NetFundingJPY sums external funding events in JPY. Account transfers are
// external to the destination account even though they are internal to the
// user; trading P&L, fees and conversions are excluded.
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

func (s *Store) PerformanceTx(ctx context.Context, tx *sql.Tx, accountID string) (Performance, error) {
	return s.performance(ctx, tx, accountID)
}

func (s *Store) performance(ctx context.Context, q querier, accountID string) (Performance, error) {
	var p Performance
	var factor, base, initial decColumn
	var updated timeColumn
	err := q.QueryRowContext(ctx, `SELECT account_id,cumulative_factor,base_equity_jpy,initial_deposit_jpy,updated_at
		FROM account_performance WHERE account_id=?`, accountID).Scan(&p.AccountID, &factor, &base, &initial, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Performance{}, ErrNotFound
	}
	if err != nil {
		return Performance{}, err
	}
	p.CumulativeFactor, p.BaseEquityJPY, p.InitialDepositJPY = dec(factor), dec(base), dec(initial)
	p.CumulativeFactorS, p.BaseEquityJPYS, p.InitialDepositJPYS = factor.text, base.text, initial.text
	p.UpdatedAt = parseTime(updated)
	return p, nil
}

func (s *Store) MarginState(ctx context.Context, accountID string) (MarginState, error) {
	return s.marginState(ctx, s.DB, accountID)
}

func (s *Store) MarginStateTx(ctx context.Context, tx *sql.Tx, accountID string) (MarginState, error) {
	return s.marginState(ctx, tx, accountID)
}

func (s *Store) marginState(ctx context.Context, q querier, accountID string) (MarginState, error) {
	var m MarginState
	var deadline timeColumn
	var neg decColumn
	var updated timeColumn
	err := q.QueryRowContext(ctx, `SELECT account_id,call_status,call_deadline,call_reason,call_market,negative_equity_jpy,updated_at
		FROM margin_states WHERE account_id=?`, accountID).Scan(&m.AccountID, &m.CallStatus, &deadline, &m.CallReason, &m.CallMarket, &neg, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return MarginState{AccountID: accountID, CallStatus: "NONE", NegativeEquityJPY: decimal.Zero, NegativeEquityJPYS: "0", UpdatedAt: s.now()}, nil
	}
	if err != nil {
		return MarginState{}, err
	}
	m.CallDeadline = deadline.ptr()
	m.NegativeEquityJPY, m.NegativeEquityJPYS, m.UpdatedAt = dec(neg), neg.text, parseTime(updated)
	return m, nil
}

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
