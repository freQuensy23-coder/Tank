//go:build integration

package capture

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestStoredOrdersAreRecordedOnlyForTheAnchorThatWasLoaded(t *testing.T) {
	ctx, database, clk := testkit.Context(t), testkit.Postgres(t), testkit.Clock()
	orders, anchor := StoredOrders(database, clk), clk.Now().Add(-time.Hour)
	execute := func(sql string, args pgx.NamedArgs) {
		t.Helper()
		if _, err := database.Exec(ctx, sql, args); err != nil {
			t.Fatal(err)
		}
	}
	execute(`INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class)
VALUES ('EVT-1', 'x', 'OPEN', 'x', false, 'HIGH', @at::timestamptz, @at::timestamptz, 'LOW')`, pgx.NamedArgs{"at": anchor})
	execute(`INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor, backfill_status)
VALUES ('EVT-1', 'a:A', 1, @at::timestamptz, @at::timestamptz, 'PENDING')`, pgx.NamedArgs{"at": anchor})
	due := func() []rows.Target {
		t.Helper()
		found, err := orders.DueBackfills(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	recorded := func(want bool, write func() (bool, error)) {
		t.Helper()
		if done, err := write(); err != nil || done != want {
			t.Fatalf("recorded %v, %v", done, err)
		}
	}
	claim := func(key capturedb.TargetKey) func() (bool, error) {
		return func() (bool, error) { return orders.ClaimBackfill(ctx, key) }
	}
	finish := func(key capturedb.TargetKey, status rows.BackfillStatus, reason string) func() (bool, error) {
		return func() (bool, error) { return orders.FinishBackfill(ctx, key, status, reason) }
	}

	old := capturedb.TargetKey{EventID: "EVT-1", TokenID: "a:A", Anchor: anchor}
	recorded(true, claim(old))
	if found := due(); len(found) != 1 || found[0].BackfillStatus != rows.BackfillRunning {
		t.Fatalf("a claimed order stays due after a restart: %+v", found)
	}
	moved := old
	moved.Anchor = clk.Now()
	execute(`UPDATE tank.capture_targets SET anchor = @at::timestamptz, backfill_status = 'PENDING'`, pgx.NamedArgs{"at": moved.Anchor})
	recorded(false, finish(old, rows.BackfillComplete, ""))
	recorded(false, claim(old))
	if found := due(); len(found) != 1 || found[0].BackfillStatus != rows.BackfillPending || !found[0].Anchor.Equal(moved.Anchor) {
		t.Fatalf("%+v", found)
	}
	recorded(false, finish(moved, rows.BackfillComplete, ""))
	recorded(true, claim(moved))
	recorded(true, finish(moved, rows.BackfillFailed, "the venue is away"))
	if found := due(); len(found) != 0 {
		t.Fatalf("a finished order is due: %+v", found)
	}
	active, err := orders.Active(ctx)
	if err != nil || len(active) != 1 || *active[0].BackfillReason != "the venue is away" || active[0].BackfillFinishedAt == nil {
		t.Fatalf("%+v %v", active, err)
	}
	execute(`UPDATE tank.capture_targets SET backfill_status = 'PENDING', backfill_reason = NULL, backfill_finished_at = NULL`, nil)
	recorded(true, claim(moved))
}
