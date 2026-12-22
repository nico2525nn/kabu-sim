package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// IdemCommand identifies a request that may be sent more than once. A command
// that accepts one calls ReplayTx first and SaveReceiptTx last, both in the
// transaction that does the work, so the work and its receipt are saved
// together or not at all. A nil command is a request without a key.
type IdemCommand struct{ Key, Hash, Method, Path string }

type IdempotencyRecord struct {
	Status       int
	ResponseBody string
	RequestHash  string
}

var errIdempotencyConflict = Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)

func (s *Store) Idempotency(ctx context.Context, userID, key string) (IdempotencyRecord, bool, error) {
	return idempotency(ctx, s.DB, userID, key)
}

func idempotency(ctx context.Context, q querier, userID, key string) (IdempotencyRecord, bool, error) {
	var r IdempotencyRecord
	err := q.QueryRowContext(ctx, `SELECT status,response_body,request_hash FROM idempotency_keys WHERE user_id=? AND key=?`, userID, key).
		Scan(&r.Status, &r.ResponseBody, &r.RequestHash)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, err
	}
	return r, true, nil
}

// Replay reads the receipt of a command that already ran into out. Commands
// whose checks would refuse a repeat call it before those checks; it does not
// replace ReplayTx.
func (s *Store) Replay(ctx context.Context, userID string, cmd *IdemCommand, out any) (bool, error) {
	return replay(ctx, s.DB, userID, cmd, out)
}

func (s *Store) ReplayTx(ctx context.Context, tx *sql.Tx, userID string, cmd *IdemCommand, out any) (bool, error) {
	return replay(ctx, tx, userID, cmd, out)
}

func replay(ctx context.Context, q querier, userID string, cmd *IdemCommand, out any) (bool, error) {
	if cmd == nil {
		return false, nil
	}
	rec, found, err := idempotency(ctx, q, userID, cmd.Key)
	if err != nil || !found {
		return false, err
	}
	if rec.RequestHash != cmd.Hash {
		return false, errIdempotencyConflict
	}
	return true, json.Unmarshal([]byte(rec.ResponseBody), out)
}

// SaveReceiptTx records the response a repeat of the command gets. The final
// newline is the one the HTTP layer writes, so a repeat gets the same bytes.
func (s *Store) SaveReceiptTx(ctx context.Context, tx *sql.Tx, userID string, cmd *IdemCommand, status int, response any) error {
	if cmd == nil {
		return nil
	}
	body, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys(user_id,key,method,path,request_hash,status,response_body,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, userID, cmd.Key, cmd.Method, cmd.Path, cmd.Hash, status, string(body)+"\n", s.nowString())
	return err
}
