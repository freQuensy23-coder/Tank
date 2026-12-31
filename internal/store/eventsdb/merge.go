package eventsdb

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	mergeTimes = `UPDATE tank.events t SET known_at = LEAST(t.known_at, s.known_at),
	last_news_at = GREATEST(t.last_news_at, s.last_news_at)
FROM tank.events s WHERE t.event_id = @survivor AND s.event_id = @absorbed`

	mergeItems = `UPDATE tank.items SET event_id = @survivor,
	route = coalesce(route, '{}') || jsonb_build_object('handed_from', event_id)
WHERE event_id = @absorbed`

	mergeMilestones = `UPDATE tank.milestones SET event_id = @survivor WHERE event_id = @absorbed`

	mergeAbsorbed = `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = @survivor WHERE event_id = @absorbed`
)

var onlyArticle = store.StoryOf("@event::text") + `SELECT EXISTS (SELECT 1 FROM tank.items WHERE item_id = @item AND event_id = @event)
	AND NOT EXISTS (SELECT 1 FROM tank.items WHERE event_id = @event AND item_id <> @item AND status <> 'EVIDENCE')
	AND NOT EXISTS (SELECT 1 FROM tank.decisions JOIN story USING (event_id))
	AND NOT EXISTS (SELECT 1 FROM tank.milestones WHERE event_id = @event AND status = 'ARMED')`

func OnlyArticle(ctx context.Context, q store.Querier, eventID, itemID string) (bool, error) {
	only, _, err := store.One[bool](ctx, q, onlyArticle, pgx.NamedArgs{"event": eventID, "item": itemID})
	return only, err
}

func Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string) error {
	locked, err := Lock(ctx, tx, survivorID, absorbedID)
	if err != nil {
		return err
	}
	for _, id := range []string{absorbedID, survivorID} {
		event, found := locked[id]
		if !found {
			return missing("evt.events", id)
		}
		if event.MergedInto != nil {
			return ErrMerged
		}
	}
	args := pgx.NamedArgs{"survivor": survivorID, "absorbed": absorbedID}
	for _, step := range []string{mergeTimes, mergeItems, mergeMilestones, mergeAbsorbed} {
		if _, err := store.Affected(ctx, tx, step, args); err != nil {
			return err
		}
	}
	return cancelRepeated(ctx, tx, survivorID)
}

func cancelRepeated(ctx context.Context, tx store.Tx, eventID string) error {
	armed, err := store.Collect[rows.Milestone](ctx, tx, armedMilestones, pgx.NamedArgs{"event": eventID})
	if err != nil {
		return err
	}
	repeated, named := []string{}, map[string]bool{}
	for _, milestone := range armed {
		name := milestoneName(milestone.Text)
		if named[name] {
			repeated = append(repeated, milestone.MilestoneID)
		}
		named[name] = true
	}
	_, err = store.Affected(ctx, tx, cancelMilestones, pgx.NamedArgs{"ids": repeated})
	return err
}
