package eventsdb

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	mergeBlocked = `SELECT EXISTS (SELECT 1 FROM tank.calls WHERE event_id = @absorbed AND closed_at IS NULL)
	OR EXISTS (SELECT 1 FROM tank.telegram_messages
		WHERE event_id = @absorbed AND direction = 'OUT' AND kind = 'CARD' AND status = 'PENDING')`

	mergeTimes = `UPDATE tank.events t SET known_at = LEAST(t.known_at, s.known_at),
	last_news_at = GREATEST(t.last_news_at, s.last_news_at)
FROM tank.events s WHERE t.event_id = @survivor AND s.event_id = @absorbed`

	mergeReadings = `WITH moved AS (
	UPDATE tank.event_items SET event_id = @survivor WHERE event_id = @absorbed RETURNING reading_id, created_at)
SELECT reading_id FROM moved ORDER BY created_at, reading_id COLLATE "C"`

	mergeConditions = `UPDATE tank.watches SET status = 'CANCELLED'
WHERE event_id = @absorbed AND kind = 'METRIC' AND status = 'ARMED'`

	mergeWatches = `UPDATE tank.watches SET event_id = @survivor WHERE event_id = @absorbed AND kind <> 'METRIC'`

	mergeMilestones = `UPDATE tank.watches o SET status = 'CANCELLED'
WHERE o.event_id = @survivor AND o.kind = 'MILESTONE' AND o.status IN ('ARMED', 'FIRED')
	AND EXISTS (SELECT 1 FROM tank.watches n
		WHERE n.event_id = o.event_id AND n.kind = 'MILESTONE' AND n.text = o.text AND n.status IN ('ARMED', 'FIRED')
			AND (n.created_at, n.watch_id COLLATE "C") > (o.created_at, o.watch_id COLLATE "C"))`

	mergeAbsorbed = `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = @survivor WHERE event_id = @absorbed`
)

func Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string) (movedReadings []string, err error) {
	locked, err := Lock(ctx, tx, survivorID, absorbedID)
	if err != nil {
		return nil, err
	}
	for _, id := range []string{absorbedID, survivorID} {
		event, found := locked[id]
		if !found {
			return nil, missing("evt.events", id)
		}
		if event.MergedInto != nil {
			return nil, ErrMerged
		}
	}
	args := pgx.NamedArgs{"survivor": survivorID, "absorbed": absorbedID}
	blocked, _, err := store.One[bool](ctx, tx, mergeBlocked, args)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrMergeBlocked
	}
	if movedReadings, err = store.Collect[string](ctx, tx, mergeReadings, args); err != nil {
		return nil, err
	}
	for _, step := range []string{mergeTimes, mergeConditions, mergeWatches, mergeMilestones, mergeAbsorbed} {
		if _, err = store.Affected(ctx, tx, step, args); err != nil {
			return nil, err
		}
	}
	return movedReadings, nil
}
