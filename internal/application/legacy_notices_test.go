package application

import (
	"context"
	"strings"
	"testing"

	"kabu-sim/internal/domain/rules"
)

// Execution notices read as Japanese sentences, and those stored by earlier
// builds ("7203 BUY 10 @ 1000") are reworded from their order and fill.
func TestExecutionNoticesAreReadableAndLegacyOnesReworded(t *testing.T) {
	e := newEnv(t, rules.Easy, "1000")
	ctx := context.Background()
	f := e.easyBuy("10000")
	list, err := e.store.Notifications(ctx, e.user.ID, 10, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("notifications %v %v", list, err)
	}
	if list[0].Title != "Toyota 買付が約定しました" || list[0].Body != "7203 10株 @ ¥1,000" {
		t.Fatalf("new notice: %q / %q", list[0].Title, list[0].Body)
	}
	legacy, err := e.store.CreateNotification(ctx, e.user.ID, "EXECUTION", "約定", "7203 BUY 10 @ 1000",
		map[string]any{"orderId": f.OrderID, "fillId": f.ID})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.RewriteLegacyNotices(ctx); err != nil || n != 1 {
		t.Fatalf("rewrite n=%d err=%v", n, err)
	}
	list, _ = e.store.Notifications(ctx, e.user.ID, 10, false)
	for _, n := range list {
		if n.ID == legacy.ID && (n.Title != "Toyota 買付が約定しました" || !strings.Contains(n.Body, "¥1,000")) {
			t.Fatalf("legacy notice not reworded: %q / %q", n.Title, n.Body)
		}
	}
	if n, _ := e.svc.RewriteLegacyNotices(ctx); n != 0 {
		t.Fatalf("rewrite must be idempotent, reworded %d again", n)
	}
}
