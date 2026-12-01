package storage

import (
	"context"
	"database/sql"
	"errors"
)

type IdempotencyRecord struct {
	Status       int
	ResponseBody string
	RequestHash  string
}

func (s *Store) Idempotency(ctx context.Context, userID, key string) (IdempotencyRecord, bool, error) {
	var r IdempotencyRecord
	err := s.DB.QueryRowContext(ctx, `SELECT status,response_body,request_hash FROM idempotency_keys WHERE user_id=? AND key=?`, userID, key).
		Scan(&r.Status, &r.ResponseBody, &r.RequestHash)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, err
	}
	return r, true, nil
}

func (s *Store) SaveIdempotency(ctx context.Context, userID, key, method, path, hash string, status int, body string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO idempotency_keys(user_id,key,method,path,request_hash,status,response_body,created_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id,key) DO NOTHING`, userID, key, method, path, hash, status, body, s.nowString())
	return err
}

func (s *Store) IdempotencyTx(ctx context.Context, tx *sql.Tx, userID, key string) (IdempotencyRecord, bool, error) {
	var r IdempotencyRecord
	err := tx.QueryRowContext(ctx, `SELECT status,response_body,request_hash FROM idempotency_keys WHERE user_id=? AND key=?`, userID, key).
		Scan(&r.Status, &r.ResponseBody, &r.RequestHash)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, err
	}
	return r, true, nil
}

func (s *Store) SaveIdempotencyTx(ctx context.Context, tx *sql.Tx, userID, key, method, path, hash string, status int, body string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys(user_id,key,method,path,request_hash,status,response_body,created_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id,key) DO UPDATE SET status=excluded.status, response_body=excluded.response_body
		WHERE idempotency_keys.request_hash=excluded.request_hash`, userID, key, method, path, hash, status, body, s.nowString())
	return err
}
