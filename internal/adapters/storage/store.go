package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type Store struct {
	DB    *sql.DB
	Rules rules.RuleSet
	// Now is injectable for tests and jobs. Production uses time.Now.
	Now func() time.Time
	// DepositFinalize runs inside the deposit transaction. The application
	// installs it to perform collateral top-up, negative-state reset and the
	// complete AccountSummary snapshot before the durable response is saved.
	DepositFinalize     func(ctx context.Context, tx *sql.Tx, acc Account, amount money.Money) ([]byte, error)
	NotificationChanged func(userID, kind string)
	subMu               sync.Mutex
	subOffset           int
	subPriorityOffset   int
	subOver             bool
}

func Open(path string) (*Store, error) {
	if path == "" {
		path = "data/kabu-sim.db"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// A single connection intentionally serializes SQLite writers and makes
	// BEGIN IMMEDIATE semantics dependable for order/ledger invariants.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{DB: db, Rules: rules.Current(), Now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.seedRuleProfile(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// querier is what *sql.DB and *sql.Tx share, so a statement is written once.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) migrate() error {
	body, err := migrationFS.ReadFile("migrations/001_init.sql")
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec(string(body)); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	// Additive compatibility for databases created by an earlier build of the
	// initial schema. Fresh databases already contain these columns.
	compat := []struct{ table, column, def string }{
		{"ledger_entries", "amount_jpy", "TEXT NOT NULL DEFAULT ''"},
		{"instruments", "name_en", "TEXT NOT NULL DEFAULT ''"},
		{"instruments", "segment", "TEXT NOT NULL DEFAULT ''"},
		{"instruments", "sector", "TEXT NOT NULL DEFAULT ''"},
		{"holdings", "transferred_quantity", "TEXT NOT NULL DEFAULT '0'"},
		{"notifications", "dedupe_key", "TEXT NOT NULL DEFAULT ''"},
		{"reservations", "margin_position_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "origin_position_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "lot_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "parent_lot_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "open_order_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "open_fill_id", "TEXT NOT NULL DEFAULT ''"},
		{"margin_positions", "lineage_state", "TEXT NOT NULL DEFAULT 'EXACT'"},
		{"fills", "margin_position_id", "TEXT NOT NULL DEFAULT ''"},
		{"fills", "settled_amount", "TEXT NOT NULL DEFAULT ''"},
		{"performance_flow_events", "applied_adjustment_jpy", "TEXT NOT NULL DEFAULT '0'"},
		{"performance_flow_margin_facts", "cash_baked_jpy", "TEXT NOT NULL DEFAULT '0'"},
		{"performance_flow_spot_facts", "movement_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"holding_movements", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"fills", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"transfers", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"margin_collateral_events", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"margin_accrual_events", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"performance_flow_events", "operation_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"quotes", "daily_time", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range compat {
		ok, err := s.hasColumn(c.table, c.column)
		if err != nil {
			return err
		}
		if !ok {
			if _, err := s.DB.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.def); err != nil {
				return fmt.Errorf("migration %s.%s: %w", c.table, c.column, err)
			}
		}
	}
	if _, err := s.DB.Exec(`UPDATE margin_positions SET lot_id=id WHERE lot_id=''`); err != nil {
		return fmt.Errorf("backfill margin lot ids: %w", err)
	}
	if err := s.normalizeQuoteTimes(); err != nil {
		return fmt.Errorf("normalize quote times: %w", err)
	}
	if err := s.migratePerformanceFlowAdjustments(); err != nil {
		return err
	}
	if err := s.backfillMarginOriginAccounts(); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_notifications_dedupe ON notifications(user_id, dedupe_key) WHERE dedupe_key<>''`); err != nil {
		return err
	}
	// Existing rows get stable lineage defaults; fresh rows are linked directly
	// by the order/fill writers. Legacy opening matches must be unique within
	// the account, otherwise the lineage is explicitly ambiguous.
	if _, err := s.DB.Exec(`UPDATE margin_positions SET origin_position_id=id WHERE origin_position_id=''`); err != nil {
		return fmt.Errorf("backfill margin origins: %w", err)
	}
	if _, err := s.DB.Exec(`UPDATE fills SET margin_position_id=COALESCE((SELECT o.margin_position_id FROM orders o WHERE o.id=fills.order_id),'')
		WHERE margin_position_id='' AND effect='CLOSE'`); err != nil {
		return fmt.Errorf("backfill fill positions: %w", err)
	}
	if _, err := s.DB.Exec(`UPDATE margin_positions SET open_fill_id=(
		SELECT f.id FROM fills f WHERE f.instrument_id=margin_positions.instrument_id
		AND f.account_id=margin_positions.account_id AND f.product='MARGIN' AND f.effect='OPEN'
		AND f.side=CASE margin_positions.side WHEN 'SHORT' THEN 'SELL' ELSE 'BUY' END
		AND f.filled_at=margin_positions.opened_at LIMIT 1)
		WHERE open_fill_id='' AND (SELECT COUNT(*) FROM fills f WHERE f.instrument_id=margin_positions.instrument_id
		AND f.account_id=margin_positions.account_id AND f.product='MARGIN' AND f.effect='OPEN'
		AND f.side=CASE margin_positions.side WHEN 'SHORT' THEN 'SELL' ELSE 'BUY' END
		AND f.filled_at=margin_positions.opened_at)=1`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`UPDATE margin_positions SET lineage_state='AMBIGUOUS' WHERE open_fill_id='' AND status IN ('OPEN','CLOSED')`); err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES(1, ?)`, s.nowString())
	return err
}

// normalizeQuoteTimes rewrites the times that earlier versions stored with a
// varying width, which would not compare correctly with new ones. Observations
// are not rewritten: they are many, short-lived, and differ only within a second.
func (s *Store) normalizeQuoteTimes() error {
	rows, err := s.DB.Query(`SELECT instrument_id,market_time,provider_time,received_at FROM quotes
		WHERE length(market_time)<>30 OR length(provider_time) NOT IN (0,30) OR length(received_at)<>30`)
	if err != nil {
		return err
	}
	var updates [][]any
	for rows.Next() {
		var id string
		var stored [3]string
		if err := rows.Scan(&id, &stored[0], &stored[1], &stored[2]); err != nil {
			rows.Close()
			return err
		}
		args := make([]any, 0, 4)
		for _, text := range stored {
			// An unreadable time stays as it is: reading that quote reports it,
			// and one damaged price must not keep the server from starting.
			if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
				text = fmtSortable(t)
			}
			args = append(args, text)
		}
		updates = append(updates, append(args, id))
	}
	if err := closeRows(rows); err != nil {
		return err
	}
	for _, args := range updates {
		if _, err := s.DB.Exec(`UPDATE quotes SET market_time=?,provider_time=?,received_at=? WHERE instrument_id=?`, args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedRuleProfile() error {
	b, err := json.Marshal(s.Rules)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT OR IGNORE INTO rule_profiles(version,profile_json,created_at) VALUES(?,?,?)`, s.Rules.Version, string(b), s.nowString())
	return err
}

func (s *Store) SaveRuleProfile(profile rules.RuleSet) error {
	b, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT OR IGNORE INTO rule_profiles(version,profile_json,created_at) VALUES(?,?,?)`, profile.Version, string(b), s.nowString())
	return err
}

// RuleProfile reads a recorded profile, through tx when it is not nil.
func (s *Store) RuleProfile(ctx context.Context, tx *sql.Tx, version string) (rules.RuleSet, error) {
	if tx != nil {
		return ruleProfile(ctx, tx, version)
	}
	return ruleProfile(ctx, s.DB, version)
}

func ruleProfile(ctx context.Context, q querier, version string) (rules.RuleSet, error) {
	var data string
	err := q.QueryRowContext(ctx, `SELECT profile_json FROM rule_profiles WHERE version=?`, version).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return rules.RuleSet{}, ErrNotFound
	}
	if err != nil {
		return rules.RuleSet{}, err
	}
	var profile rules.RuleSet
	if err := json.Unmarshal([]byte(data), &profile); err != nil {
		return rules.RuleSet{}, err
	}
	return profile, nil
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) nowString() string { return s.now().Format(time.RFC3339Nano) }

func NewID(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + "_" + hex.EncodeToString(b)
}

// closeRows ends a fully iterated result set. rows.Next also returns false when
// reading fails, so a total built without this check may be silently partial.
func closeRows(rows *sql.Rows) error {
	return errors.Join(rows.Err(), rows.Close())
}

func decs(d decimal.Decimal) string { return d.String() }

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// fmtSortable writes a time of the quotes and observations tables. Its fixed width
// makes text order equal to time order, so SQL compares the plain columns and
// their indexes apply. fmtTime drops trailing zeros and does not have that.
func fmtSortable(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

// fmtCutoff writes a whole-second time for "column < ?" on the tables written with
// fmtTime. Without the zone letter it sorts before every time of its own second;
// with it, "00:00:00.5Z" would count as before "00:00:00Z".
func fmtCutoff(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05")
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Tx runs fn in a transaction, rolling back on error or panic. No network
// call may be made from inside fn.
func (s *Store) Tx(ctx context.Context, fn func(*sql.Tx) error) (err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
			return
		}
		err = tx.Commit()
	}()
	return fn(tx)
}

var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrForbidden  = errors.New("forbidden")
	ErrValidation = errors.New("validation")
)

// AppError carries an API-safe code and whether a retry can help.
type AppError struct {
	Code      string
	Message   string
	Retryable bool
	Status    int
	Extra     map[string]any
}

func (e *AppError) Error() string { return e.Message }

func Err(code, msg string, status int) *AppError {
	return &AppError{Code: code, Message: msg, Status: status}
}

// NotFoundAs gives a missing row the message the user should see. Any other
// failure stays what it is: a broken database is not "not found".
func NotFoundAs(err error, missing *AppError) error {
	if errors.Is(err, ErrNotFound) {
		return missing
	}
	return err
}

// NextAuditSeqTx returns a persistent monotonic sequence within the caller's
// transaction. It is the causal order for normal spot/margin/flow operations;
// SPLIT effective dates remain ordered by their market-local effective time.
func (s *Store) NextAuditSeqTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_sequence(id,value) VALUES(1,1)
		ON CONFLICT(id) DO UPDATE SET value=value+1`); err != nil {
		return 0, err
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT value FROM audit_sequence WHERE id=1`).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}

// migratePerformanceFlowAdjustments changes the old (action,event,account)
// primary key, which could not represent two origins in one transfer, into the
// per-origin before/after correction table. The old delta is preserved as the
// after-boundary delta; before-delta stays zero for legacy rows.
func (s *Store) migratePerformanceFlowAdjustments() error {
	ok, err := s.hasColumn("performance_flow_adjustments", "origin_position_id")
	if err != nil || ok {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmts := []string{
		`ALTER TABLE performance_flow_adjustments RENAME TO performance_flow_adjustments_legacy9`,
		`CREATE TABLE performance_flow_adjustments (
			action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
			origin_position_id TEXT NOT NULL DEFAULT '',
			event_id TEXT NOT NULL,
			account_id TEXT NOT NULL,
			before_delta_jpy TEXT NOT NULL DEFAULT '0',
			after_delta_jpy TEXT NOT NULL DEFAULT '0',
			applied_at TEXT NOT NULL,
			PRIMARY KEY (action_id, origin_position_id, event_id, account_id)
		)`,
		`INSERT INTO performance_flow_adjustments(action_id,origin_position_id,event_id,account_id,before_delta_jpy,after_delta_jpy,applied_at)
		 SELECT action_id,'',event_id,account_id,'0',delta_jpy,applied_at FROM performance_flow_adjustments_legacy9`,
		`DROP TABLE performance_flow_adjustments_legacy9`,
		`CREATE INDEX IF NOT EXISTS idx_performance_flow_adj_event ON performance_flow_adjustments(event_id, account_id)`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrate performance_flow_adjustments: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) backfillMarginOriginAccounts() error {
	stmts := []string{
		`INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		 SELECT COALESCE(NULLIF(origin_position_id,''),id),account_id,opened_at FROM margin_positions`,
		`INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		 SELECT f.origin_position_id,f.account_id,e.occurred_at FROM performance_flow_margin_facts f
		 JOIN performance_flow_events e ON e.id=f.event_id`,
		`INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		 SELECT COALESCE(NULLIF(p.origin_position_id,''),p.id),t.from_account_id,t.created_at
		 FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
		 JOIN margin_positions p ON p.id=ti.margin_position_id OR p.id=json_extract(ti.detail_json,'$.newPositionId')
		 WHERE ti.kind='MARGIN'`,
		`INSERT OR IGNORE INTO margin_origin_accounts(origin_position_id,account_id,first_seen)
		 SELECT COALESCE(NULLIF(p.origin_position_id,''),p.id),t.to_account_id,t.created_at
		 FROM transfer_items ti JOIN transfers t ON t.id=ti.transfer_id
		 JOIN margin_positions p ON p.id=ti.margin_position_id OR p.id=json_extract(ti.detail_json,'$.newPositionId')
		 WHERE ti.kind='MARGIN'`,
	}
	for _, q := range stmts {
		if _, err := s.DB.Exec(q); err != nil {
			return fmt.Errorf("backfill margin origin accounts: %w", err)
		}
	}
	return nil
}
