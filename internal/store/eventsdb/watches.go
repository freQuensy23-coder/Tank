package eventsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	watchColumns = `watch_id, event_id, token_id, kind, origin, role, text, expr, source_id, due_at, expires_at, status,
	needs_clear, fired_at, consumed_at, created_at, every_min`

	watchesOfEvent = `SELECT ` + watchColumns + ` FROM tank.watches WHERE event_id = @event_id
ORDER BY created_at, watch_id COLLATE "C"`

	insertWatch = `INSERT INTO tank.watches (` + watchColumns + `)
VALUES (@id, @event_id, @token_id, @kind, @origin, @role, @text, @expr::jsonb, @source_id, @due_at::timestamptz,
	@expires_at::timestamptz, @status, @needs_clear, @fired_at::timestamptz, @consumed_at::timestamptz,
	@created_at::timestamptz, @every_min::int)`

	liveWatches = `SELECT ` + watchColumns + ` FROM tank.watches
WHERE (status = 'ARMED' OR (status = 'FIRED' AND kind = 'MILESTONE')) AND kind = @kind
ORDER BY due_at, watch_id COLLATE "C"`

	setWatch = `UPDATE tank.watches SET status = @to,
	fired_at = CASE WHEN @to = 'FIRED' THEN @now::timestamptz ELSE fired_at END
WHERE watch_id = @id AND status = ANY(@from::text[]) RETURNING ` + watchColumns

	fireWatch = `UPDATE tank.watches SET status = 'FIRED', fired_at = @at::timestamptz
WHERE watch_id = @id AND status = 'ARMED' AND NOT needs_clear AND expires_at > @at::timestamptz
RETURNING ` + watchColumns

	clearWatch = `UPDATE tank.watches SET needs_clear = false WHERE watch_id = @id AND status = 'ARMED' AND needs_clear`

	consumeWatches = `UPDATE tank.watches SET consumed_at = @now::timestamptz
WHERE watch_id = ANY(@ids::text[]) AND consumed_at IS NULL
	AND status = CASE kind WHEN 'MILESTONE' THEN 'CONFIRMED' ELSE 'FIRED' END`

	untoldMilestones = `SELECT ` + watchColumns + ` FROM tank.watches
WHERE event_id = @event_id AND kind = 'MILESTONE' AND status = 'CONFIRMED' AND consumed_at IS NULL
ORDER BY created_at, watch_id COLLATE "C"`

	nextTick = `UPDATE tank.watches SET due_at = @due_at::timestamptz
WHERE watch_id = @id AND kind = 'SCHEDULE' AND status = 'ARMED'`

	cancelObsolete = `UPDATE tank.watches SET status = 'CANCELLED'
WHERE status = 'ARMED' AND (origin = 'DECISION' OR kind = 'METRIC' AND strpos(expr::text, '"price.repricing_band"') > 0)`

	fastSources = `SELECT source_id FROM tank.watches
WHERE (status = 'ARMED' OR (status = 'FIRED' AND kind = 'MILESTONE')) AND kind = 'MILESTONE' AND source_id IS NOT NULL
	AND due_at <= @now::timestamptz + interval '5 minutes' AND expires_at > @now::timestamptz
GROUP BY source_id ORDER BY source_id COLLATE "C"`
)

func AddWatch(ctx context.Context, tx store.Tx, w rows.Watch) error {
	var docs documents
	args := cleaned(pgx.NamedArgs{
		"id": w.WatchID, "event_id": w.EventID, "token_id": w.TokenID, "kind": string(w.Kind), "origin": w.Origin,
		"role": w.Role, "text": w.Text, "expr": docs.add(w.Expr), "source_id": w.SourceID, "due_at": w.DueAt,
		"expires_at": w.ExpiresAt, "status": string(w.Status), "needs_clear": w.NeedsClear, "fired_at": w.FiredAt,
		"consumed_at": w.ConsumedAt, "created_at": w.CreatedAt, "every_min": w.EveryMin,
	})
	if docs.err != nil {
		return docs.err
	}
	_, err := store.Affected(ctx, tx, insertWatch, args)
	return err
}

func LiveWatches(ctx context.Context, q store.Querier, kind rows.WatchKind) ([]rows.Watch, error) {
	return store.Collect[rows.Watch](ctx, q, liveWatches, pgx.NamedArgs{"kind": string(kind)})
}

func SetWatch(ctx context.Context, tx store.Tx, watchID string, from []rows.WatchStatus, to rows.WatchStatus, now time.Time) (*rows.Watch, error) {
	names := make([]string, len(from))
	for i, status := range from {
		names[i] = string(status)
	}
	return optional[rows.Watch](ctx, tx, setWatch,
		pgx.NamedArgs{"id": watchID, "from": names, "to": string(to), "now": now})
}

func Fire(ctx context.Context, tx store.Tx, watchID string, at time.Time) (*rows.Watch, error) {
	return optional[rows.Watch](ctx, tx, fireWatch, pgx.NamedArgs{"id": watchID, "at": at})
}

func ClearWatch(ctx context.Context, tx store.Tx, watchID string) (changed bool, err error) {
	n, err := store.Affected(ctx, tx, clearWatch, pgx.NamedArgs{"id": watchID})
	return n == 1, err
}

func ConsumeWatches(ctx context.Context, tx store.Tx, watchIDs []string, now time.Time) error {
	if len(watchIDs) == 0 {
		return nil
	}
	_, err := store.Affected(ctx, tx, consumeWatches, pgx.NamedArgs{"ids": watchIDs, "now": now})
	return err
}

func CancelObsoleteWatches(ctx context.Context, q store.Querier) (cancelled int64, err error) {
	return store.Affected(ctx, q, cancelObsolete, nil)
}

func UntoldMilestones(ctx context.Context, q store.Querier, eventID string) ([]rows.Watch, error) {
	return store.Collect[rows.Watch](ctx, q, untoldMilestones, pgx.NamedArgs{"event_id": eventID})
}

func NextTick(ctx context.Context, tx store.Tx, watchID string, dueAt time.Time) error {
	_, err := store.Affected(ctx, tx, nextTick, pgx.NamedArgs{"id": watchID, "due_at": dueAt})
	return err
}

func FastSources(ctx context.Context, q store.Querier, now time.Time) ([]string, error) {
	return store.Collect[string](ctx, q, fastSources, pgx.NamedArgs{"now": now})
}
