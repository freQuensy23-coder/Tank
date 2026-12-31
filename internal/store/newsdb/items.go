package newsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Stage int

const (
	StageFetch Stage = iota
	StageFilter
	StageRoute
)

const itemColumns = `item_id, source_id, external_id, feed, url, title, body, content_hash, meta, published_at,
	published_precision, observed_at, status, outcome, duplicate_of, priority, attempts, next_attempt_at, relevance,
	route, scoring_calls, scoring_tokens_in, scoring_tokens_out, scored_at, session_id, event_id`

func (s Stage) condition() (string, error) {
	switch s {
	case StageFetch:
		return `status = 'NEW' AND content_hash IS NULL`, nil
	case StageFilter:
		return `status = 'NEW' AND content_hash IS NOT NULL AND relevance IS NULL`, nil
	case StageRoute:
		return `status = 'NEW' AND content_hash IS NOT NULL AND relevance IS NOT NULL`, nil
	}
	return "", fault.Value("Unknown item stage %d", int(s))
}

func Get(ctx context.Context, q store.Querier, itemID string) (*rows.Item, error) {
	row, found, err := store.One[rows.Item](ctx, q, `SELECT `+itemColumns+` FROM tank.items WHERE item_id = @id`,
		pgx.NamedArgs{"id": itemID})
	if err != nil || !found {
		return nil, err
	}
	return &row, nil
}

func Known(ctx context.Context, q store.Querier, sourceID string, externalIDs []string) (map[string]string, error) {
	type pair struct{ ExternalID, ItemID string }
	asked := make([]string, len(externalIDs))
	for i, id := range externalIDs {
		asked[i] = store.CleanText(id)
	}
	found, err := store.Collect[pair](ctx, q, `SELECT external_id, item_id FROM tank.items
		WHERE source_id = @source AND external_id = ANY(@ids::text[])`,
		pgx.NamedArgs{"source": sourceID, "ids": asked})
	if err != nil {
		return nil, err
	}
	known := make(map[string]string, len(found))
	for _, row := range found {
		known[row.ExternalID] = row.ItemID
	}
	return known, nil
}

func SessionItems(ctx context.Context, q store.Querier, sessionID string, status rows.ItemStatus) ([]rows.Item, error) {
	return store.Collect[rows.Item](ctx, q, `SELECT `+itemColumns+` FROM tank.items
		WHERE session_id = @session AND (@status::text = '' OR status = @status::text)
		ORDER BY observed_at, item_id COLLATE "C"`,
		pgx.NamedArgs{"session": sessionID, "status": string(status)})
}

func EventItems(ctx context.Context, q store.Querier, eventID string) ([]rows.Item, error) {
	return store.Collect[rows.Item](ctx, q, `SELECT `+itemColumns+` FROM tank.items
		WHERE event_id = @event AND status <> 'EVIDENCE' ORDER BY observed_at, item_id COLLATE "C"`,
		pgx.NamedArgs{"event": eventID})
}

func Due(ctx context.Context, q store.Querier, stage Stage, now time.Time, busy []string, n int) ([]rows.Item, error) {
	condition, err := stage.condition()
	if err != nil || n <= 0 {
		return nil, err
	}
	return store.Collect[rows.Item](ctx, q, `SELECT `+itemColumns+` FROM tank.items
		WHERE `+condition+` AND next_attempt_at <= @now::timestamptz AND NOT item_id = ANY(@busy::text[])
		ORDER BY priority, next_attempt_at, item_id COLLATE "C" LIMIT @n::bigint`,
		pgx.NamedArgs{"now": now, "busy": list(busy), "n": n})
}

func Insert(ctx context.Context, tx store.Tx, item rows.Item) (inserted bool, err error) {
	args := textArgs(item)
	due, priority := item.NextAttemptAt, item.Priority
	if due.IsZero() {
		due = item.ObservedAt
	}
	if priority == 0 {
		priority = 1
	}
	for name, value := range (pgx.NamedArgs{
		"source": item.SourceID, "external": store.CleanText(item.ExternalID), "feed": cleaned(item.Feed),
		"observed_at": item.ObservedAt, "status": string(item.Status), "outcome": cleaned(item.Outcome),
		"duplicate_of": item.DuplicateOf, "priority": priority, "attempts": item.Attempts, "due": due,
		"route": item.Route, "calls": item.ScoringCalls, "tokens_in": item.ScoringTokensIn,
		"tokens_out": item.ScoringTokensOut, "scored_at": item.ScoredAt, "session": item.SessionID,
		"event": item.EventID,
	}) {
		args[name] = value
	}
	return changed(ctx, tx, `INSERT INTO tank.items (`+itemColumns+`) VALUES (
			@id, @source, @external, @feed, @url, @title, @body, @content_hash, @meta::jsonb, @published_at::timestamptz,
			@published_precision, @observed_at::timestamptz, @status, @outcome, @duplicate_of, @priority, @attempts,
			@due::timestamptz, @relevance, @route::jsonb, @calls, @tokens_in, @tokens_out, @scored_at::timestamptz,
			@session, @event)
		ON CONFLICT DO NOTHING`, args)
}

func SetText(ctx context.Context, tx store.Tx, item rows.Item, now time.Time) (bool, error) {
	if item.Body == nil || item.ContentHash == nil {
		return false, fault.Value("Item %s has no complete text", item.ItemID)
	}
	args := textArgs(item)
	args["now"] = now
	return changed(ctx, tx, `UPDATE tank.items SET url = @url, title = @title, body = @body, content_hash = @content_hash,
			meta = @meta::jsonb, published_at = @published_at::timestamptz, published_precision = @published_precision,
			relevance = @relevance::float8, outcome = NULL, attempts = 0, next_attempt_at = @now::timestamptz
		WHERE item_id = @id AND status = 'NEW' AND content_hash IS NULL`, args)
}

func textArgs(item rows.Item) pgx.NamedArgs {
	meta := item.Meta
	if meta == nil {
		meta = record.Record{}
	}
	var precision *string
	if item.PublishedPrecision != nil {
		text := string(*item.PublishedPrecision)
		precision = &text
	}
	return pgx.NamedArgs{
		"id": item.ItemID, "url": cleaned(item.URL), "title": cleaned(item.Title), "body": cleaned(item.Body),
		"content_hash": item.ContentHash, "meta": meta,
		"published_at": item.PublishedAt, "published_precision": precision, "relevance": item.Relevance,
	}
}

func changed(ctx context.Context, q store.Querier, sql string, args pgx.NamedArgs) (bool, error) {
	n, err := store.Affected(ctx, q, sql, args)
	return n > 0, err
}
