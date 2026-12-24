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
	siblingSQL = `SELECT s.item_id FROM tank.items s JOIN tank.agent_sessions a USING (session_id)
WHERE s.source_id = @source AND s.item_id <> @id
	AND s.observed_at BETWEEN @since::timestamptz AND @now::timestamptz
	AND s.status = 'WITH_AGENT' AND s.route->>'decision' = 'NEW_SESSION' AND a.event_id IS NULL
	AND (s.meta->>'repository' = nullif(@repository::text, '') OR s.meta->'assets' ?| @assets::text[])
ORDER BY s.observed_at, s.item_id COLLATE "C" LIMIT 1`

	instrumentSQL = `WITH RECURSIVE related AS (
	SELECT i.item_id, i.observed_at, coalesce(i.route->>'event_id', a.event_id) AS event_id
	FROM tank.items i LEFT JOIN tank.agent_sessions a ON a.session_id = i.session_id AND a.status <> 'FAILED'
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

	candidatesSQL = `SELECT e.event_id, e.statement, e.token_ids, e.entities, e.stage, e.assessment, e.beneficiaries
FROM tank.events e
WHERE e.last_news_at BETWEEN @since::timestamptz AND @now::timestamptz AND e.lifecycle = 'OPEN'
	AND EXISTS (SELECT 1 FROM tank.agent_sessions a WHERE a.event_id = e.event_id AND a.status <> 'FAILED')
ORDER BY e.event_id COLLATE "C"`

	freshNewsSQL = `UPDATE tank.events SET last_news_at = greatest(last_news_at, @now::timestamptz) WHERE event_id = @id`

	unfinishedSQL = `SELECT item_id, outcome, observed_at, coalesce((route->>'reanalysis')::int, 0) + 1 AS number
FROM tank.items
WHERE status = 'FAILED' AND outcome = ANY(@outcomes::text[]) AND (@ids::text[] IS NULL OR item_id = ANY(@ids::text[]))
ORDER BY observed_at, item_id COLLATE "C" LIMIT @n`

	lockItemSQL = `SELECT status, outcome, session_id, route FROM tank.items WHERE item_id = @id FOR NO KEY UPDATE`
)

func (r *router) sibling(ctx context.Context, item rows.Item, related relation, now time.Time) (string, bool, error) {
	return store.One[string](ctx, r.Store, siblingSQL, pgx.NamedArgs{
		"source": item.SourceID, "id": item.ItemID, "since": item.ObservedAt.Add(-r.wait), "now": now,
		"repository": related.repository, "assets": list(related.assets),
	})
}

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
		Stage              string
		Assessment         *rows.Assessment
		Beneficiaries      *rows.Beneficiaries
	}
	found, err := store.Collect[open](ctx, r.Store, candidatesSQL, pgx.NamedArgs{"since": now.Add(-r.window), "now": now})
	if err != nil {
		return nil, err
	}
	events := make([]record.Record, len(found))
	for i, e := range found {
		events[i] = Event(rows.Event{
			EventID: e.EventID, Statement: e.Statement, TokenIDs: e.TokenIDs, Entities: e.Entities, Stage: e.Stage,
			Assessment: e.Assessment, Beneficiaries: e.Beneficiaries,
		})
	}
	return events, nil
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
