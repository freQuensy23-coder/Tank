//go:build integration

package eventsdb

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheMinuteTimerCanUseTheIndexOfLiveWatches(t *testing.T) {
	t.Parallel()
	err := testkit.Postgres(t).InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			return err
		}
		for sql, args := range map[string]pgx.NamedArgs{
			liveWatches: {"kind": "MILESTONE"}, fastSources: {"now": testkit.Now()},
		} {
			plan, err := store.Collect[string](ctx, tx, "EXPLAIN "+sql, args)
			if err != nil {
				return err
			}
			if text := strings.Join(plan, "\n"); !strings.Contains(text, "watches_live_idx") {
				t.Error(text)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
