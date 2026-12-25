package eventsdb

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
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
WHERE event_id = @absorbed AND kind IN ('METRIC', 'SCHEDULE') AND status = 'ARMED'`

	mergeWatches = `UPDATE tank.watches SET event_id = @survivor WHERE event_id = @absorbed AND kind NOT IN ('METRIC', 'SCHEDULE')`

	mergeMilestones = `SELECT watch_id, text FROM tank.watches
WHERE event_id = @survivor AND kind = 'MILESTONE' AND status IN ('ARMED', 'FIRED')
ORDER BY created_at DESC, watch_id COLLATE "C" DESC`

	mergeRepeated = `UPDATE tank.watches SET status = 'CANCELLED' WHERE watch_id = ANY(@repeated::text[])`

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
	for _, step := range []string{mergeTimes, mergeConditions, mergeWatches, mergeAbsorbed} {
		if _, err = store.Affected(ctx, tx, step, args); err != nil {
			return nil, err
		}
	}
	return movedReadings, cancelRepeated(ctx, tx, args)
}

func cancelRepeated(ctx context.Context, tx store.Tx, args pgx.NamedArgs) error {
	type milestone struct{ WatchID, Text string }
	live, err := store.Collect[milestone](ctx, tx, mergeMilestones, args)
	if err != nil {
		return err
	}
	repeated, named := []string{}, map[string]bool{}
	for _, one := range live {
		name := pytext.CaseFold(pytext.CollapseSpace(one.Text))
		if named[name] {
			repeated = append(repeated, one.WatchID)
		}
		named[name] = true
	}
	_, err = store.Affected(ctx, tx, mergeRepeated, pgx.NamedArgs{"repeated": repeated})
	return err
}
