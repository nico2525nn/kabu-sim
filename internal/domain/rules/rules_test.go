package rules_test

import (
	"testing"
	"time"

	"kabu-sim/internal/domain/rules"
)

func TestHalfDayAndTimezoneBoundaries(t *testing.T) {
	r := rules.Current()
	ny, _ := time.LoadLocation("America/New_York")
	// 2026-11-27 is a US early-close policy day.
	before := time.Date(2026, 11, 27, 12, 59, 0, 0, ny)
	if open, _, _, _ := r.SessionAt(rules.US, before); !open {
		t.Fatal("US half-day should be open at 12:59 ET")
	}
	after := time.Date(2026, 11, 27, 13, 1, 0, 0, ny)
	if open, _, _, _ := r.SessionAt(rules.US, after); open {
		t.Fatal("US half-day must close at 13:00 ET")
	}
	closeAt, err := r.NextSessionClose(rules.US, before)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 27, 13, 0, 0, 0, ny).UTC()
	if !closeAt.Equal(want) {
		t.Fatalf("half-day close %s want %s", closeAt, want)
	}
	// New York DST: March 9 2026 is EDT, so 09:30 ET is 13:30 UTC.
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	jpOpen := time.Date(2026, 11, 30, 9, 0, 0, 0, tokyo)
	if open, _, _, _ := r.SessionAt(rules.JP, jpOpen); !open {
		t.Fatal("JP open")
	}
	usOpen := time.Date(2026, 3, 9, 9, 30, 0, 0, ny)
	if open, _, _, _ := r.SessionAt(rules.US, usOpen); !open {
		t.Fatal("US DST open")
	}
	if got := usOpen.UTC(); got.Hour() != 13 || got.Minute() != 30 {
		t.Fatalf("US DST UTC %s", got)
	}
	de, _ := r.AddBusinessDays(rules.US, time.Date(2026, 11, 25, 15, 0, 0, 0, ny), 2)
	if de.Weekday() == time.Saturday || de.Weekday() == time.Sunday {
		t.Fatalf("deadline landed weekend %s", de)
	}
}

func TestNextOpenUsesMinutesAndJPLunchSession(t *testing.T) {
	r := rules.Current()
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	lunch := time.Date(2026, 11, 30, 12, 0, 0, 0, tokyo)
	open, err := r.NextOpen(rules.JP, lunch)
	if err != nil {
		t.Fatal(err)
	}
	wantOpen := time.Date(2026, 11, 30, 12, 30, 0, 0, tokyo)
	if !open.In(tokyo).Equal(wantOpen) {
		t.Fatalf("JP lunch next open=%s want=%s", open.In(tokyo), wantOpen)
	}
	closeAt, err := r.NextSessionClose(rules.JP, lunch)
	if err != nil {
		t.Fatal(err)
	}
	wantClose := time.Date(2026, 11, 30, 15, 30, 0, 0, tokyo)
	if !closeAt.In(tokyo).Equal(wantClose) {
		t.Fatalf("JP lunch close=%s want=%s", closeAt.In(tokyo), wantClose)
	}
}

func TestNextOpenKeepsUSMinutesAcrossHalfDayAndDST(t *testing.T) {
	r := rules.Current()
	ny, _ := time.LoadLocation("America/New_York")
	halfdayAfter := time.Date(2026, 11, 27, 14, 0, 0, 0, ny)
	open, err := r.NextOpen(rules.US, halfdayAfter)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 30, 9, 30, 0, 0, ny)
	if !open.In(ny).Equal(want) {
		t.Fatalf("next open=%s want=%s", open.In(ny), want)
	}
	if open.UTC() != time.Date(2026, 11, 30, 14, 30, 0, 0, time.UTC) {
		t.Fatalf("EST open UTC=%s want14:30", open.UTC())
	}
	// DST: 2026-03-09 09:30 EDT is 13:30 UTC.
	dst := time.Date(2026, 3, 9, 8, 0, 0, 0, ny)
	dstOpen, err := r.NextOpen(rules.US, dst)
	if err != nil {
		t.Fatal(err)
	}
	if dstOpen.UTC() != time.Date(2026, 3, 9, 13, 30, 0, 0, time.UTC) {
		t.Fatalf("EDT open UTC=%s want13:30", dstOpen.UTC())
	}
	// Normal day close must not inherit a previous half-day.
	normalAfter := time.Date(2026, 11, 30, 14, 0, 0, 0, ny)
	closeAt, err := r.NextSessionClose(rules.US, normalAfter)
	if err != nil {
		t.Fatal(err)
	}
	if !closeAt.In(ny).Equal(time.Date(2026, 11, 30, 16, 0, 0, 0, ny)) {
		t.Fatalf("normal close=%s want16:00", closeAt.In(ny))
	}
}
