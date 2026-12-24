package capture

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
)

type storedOrders struct {
	database store.Querier
	clock    clock.Clock
}

func StoredOrders(database store.Querier, clk clock.Clock) Orders { return storedOrders{database, clk} }

func (o storedOrders) Active(ctx context.Context) ([]rows.Target, error) {
	return capturedb.Active(ctx, o.database, o.clock.Now())
}

func (o storedOrders) DueBackfills(ctx context.Context) ([]rows.Target, error) {
	return capturedb.DueBackfills(ctx, o.database, o.clock.Now())
}

func (o storedOrders) ClaimBackfill(ctx context.Context, key capturedb.TargetKey) (bool, error) {
	return capturedb.ClaimBackfill(ctx, o.database, key)
}

func (o storedOrders) FinishBackfill(ctx context.Context, key capturedb.TargetKey, status rows.BackfillStatus, reason string) (bool, error) {
	return capturedb.FinishBackfill(ctx, o.database, key, status, reason)
}
