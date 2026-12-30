package pipeline

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	instrumentSQL = `WITH RECURSIVE related AS (
	SELECT i.item_id, i.observed_at, i.event_id
	FROM tank.items i
	WHERE i.source_id = @source AND i.item_id <> @id
		AND i.observed_at BETWEEN @since::timestamptz AND @now::timestamptz
		AND i.meta->'assets' ?| @assets::text[]),
chain AS (
	SELECT r.item_id, r.observed_at, e.event_id, e.lifecycle, e.merged_into
	FROM related r JOIN tank.events e USING (event_id)
	UNION
	SELECT c.item_id, c.observed_at, e.event_id, e.lifecycle, e.merged_into
	FROM chain c JOIN tank.events e ON e.event_id = c.merged_into)
SELECT event_id FROM chain WHERE lifecycle = 'OPEN'
ORDER BY observed_at DESC, item_id COLLATE "C" DESC LIMIT 1`

	candidatesSQL = `SELECT e.event_id, e.statement, e.token_ids, e.entities
FROM tank.events e
WHERE e.last_news_at BETWEEN @since::timestamptz AND @now::timestamptz AND e.lifecycle = 'OPEN'
ORDER BY e.last_news_at DESC, e.event_id COLLATE "C"`

	unfinishedSQL = `SELECT item_id, outcome, observed_at, coalesce((route->>'reanalysis')::int, 0) + 1 AS number
FROM tank.items
WHERE status = 'FAILED' AND outcome = ANY(@outcomes::text[]) AND (@ids::text[] IS NULL OR item_id = ANY(@ids::text[]))
ORDER BY observed_at, item_id COLLATE "C" LIMIT @n`

	lockItemSQL = `SELECT status, outcome, route FROM tank.items WHERE item_id = @id FOR NO KEY UPDATE`
)

func (r *router) instrumentEvent(ctx context.Context, item rows.Item, assets []string, now time.Time) (string, bool, error) {
	return store.One[string](ctx, r.Store, instrumentSQL, pgx.NamedArgs{
		"source": instrumentSource, "id": item.ItemID, "since": now.Add(-r.window), "now": now, "assets": list(assets),
	})
}

func (r *router) openEvents(ctx context.Context, now time.Time) ([]record.Record, error) {
	type open struct {
		EventID, Statement string
		TokenIDs           []string
		Entities           []rows.Entity
	}
	found, err := store.Collect[open](ctx, r.Store, candidatesSQL, pgx.NamedArgs{"since": now.Add(-r.window), "now": now})
	if err != nil {
		return nil, err
	}
	events := make([]record.Record, len(found))
	for i, e := range found {
		events[i] = Event(rows.Event{EventID: e.EventID, Statement: e.Statement, TokenIDs: e.TokenIDs, Entities: e.Entities})
	}
	return events, nil
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
