package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
)

// Legacy databases have performance_flow_adjustments(action,event,account)
// as the primary key. The migration must rebuild that table so
// two origins can correct the same transfer event/account without losing either
// contribution. Editing 001_init.sql alone cannot change an existing PK.
func TestPerformanceAdjustmentMigrationRebuildsLegacyPrimaryKey(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/legacy-adjustments.db"
	st, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.UpsertCorporateAction(ctx, storage.CorporateAction{
		ActionKey: "legacy-adjustment-migration", InstrumentID: "JP:7203", ActionType: "SPLIT",
		ExDate: "2026-01-01", Ratio: decimal.NewFromInt(2), RatioS: "2", Currency: money.JPY, Source: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`DROP TABLE performance_flow_adjustments`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`CREATE TABLE performance_flow_adjustments (
		action_id TEXT NOT NULL,
		event_id TEXT NOT NULL,
		account_id TEXT NOT NULL,
		delta_jpy TEXT NOT NULL DEFAULT '0',
		applied_at TEXT NOT NULL,
		PRIMARY KEY (action_id, event_id, account_id)
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO performance_flow_adjustments(action_id,event_id,account_id,delta_jpy,applied_at)
		VALUES(?,?,?,?,?)`, a.ID, "pfe_legacy", "acc_legacy", "35000", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = storage.Open(path)
	if err != nil {
		t.Fatalf("reopen/migrate legacy adjustments: %v", err)
	}
	defer st.Close()
	var origin, before, after string
	if err := st.DB.QueryRow(`SELECT origin_position_id,before_delta_jpy,after_delta_jpy
		FROM performance_flow_adjustments WHERE action_id=? AND event_id=? AND account_id=?`,
		a.ID, "pfe_legacy", "acc_legacy").Scan(&origin, &before, &after); err != nil {
		t.Fatal(err)
	}
	if origin != "" || before != "0" || after != "35000" {
		t.Fatalf("legacy row migrated as origin%s before%s after%s, want ''/0/35000", origin, before, after)
	}
	// The new PK must admit two origins for the same action/event/account.
	for _, originID := range []string{"origin-a", "origin-b"} {
		if _, err := st.DB.Exec(`INSERT INTO performance_flow_adjustments
			(action_id,origin_position_id,event_id,account_id,before_delta_jpy,after_delta_jpy,applied_at)
			VALUES(?,?,?,?,?,?,?)`, a.ID, originID, "pfe_legacy", "acc_legacy", "10", "20",
			time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatalf("insert origin %s after migration: %v", originID, err)
		}
	}
	var count int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM performance_flow_adjustments WHERE event_id='pfe_legacy' AND account_id='acc_legacy'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("adjustment rows after migration = %d, want 3 (legacy + two origins)", count)
	}
}
