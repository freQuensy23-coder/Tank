package compare

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type filled struct {
	contracts.Market
	store *store.Store
	clock clock.Clock
}

func (f *filled) Wait(
	ctx context.Context, eventID, tokenID string, anchor time.Time, most time.Duration,
) (record.Record, error) {
	if _, err := store.Affected(ctx, f.store, `UPDATE tank.capture_targets
SET backfill_status = 'COMPLETE', backfill_reason = NULL, backfill_finished_at = @now
WHERE event_id = @event AND token_id = @token AND backfill_status IN ('PENDING', 'RUNNING')`,
		pgx.NamedArgs{"event": eventID, "token": tokenID, "now": f.clock.Now()}); err != nil {
		return nil, err
	}
	return f.Market.Wait(ctx, eventID, tokenID, anchor, most)
}
