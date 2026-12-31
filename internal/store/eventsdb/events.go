package eventsdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const eventColumns = `event_id, statement, token_ids, entities, lifecycle, merged_into, known_at, last_news_at`

const (
	lockEvents = `SELECT ` + eventColumns + ` FROM tank.events WHERE event_id = ANY(@ids::text[])
ORDER BY event_id COLLATE "C" FOR NO KEY UPDATE`

	survivorOf = `WITH RECURSIVE chain AS (
	SELECT event_id, merged_into FROM tank.events WHERE event_id = @id
	UNION
	SELECT e.event_id, e.merged_into FROM tank.events e JOIN chain c ON e.event_id = c.merged_into)
SELECT event_id FROM chain WHERE merged_into IS NULL`

	getEvent = `SELECT ` + eventColumns + ` FROM tank.events WHERE event_id = @id`

	createEvent = `INSERT INTO tank.events (` + eventColumns + `)
VALUES (@id, @statement, @token_ids::text[], @entities::jsonb, @lifecycle, @merged_into, @known_at::timestamptz,
	@last_news_at::timestamptz)`

	describeEvent = `UPDATE tank.events SET statement = @statement, token_ids = coalesce(@token_ids::text[], token_ids)
WHERE event_id = @id AND lifecycle <> 'MERGED'`

	freshNews = `UPDATE tank.events SET last_news_at = GREATEST(last_news_at, @now::timestamptz)
WHERE event_id = @id AND lifecycle <> 'MERGED'`
)

func Lock(ctx context.Context, tx store.Tx, ids ...string) (map[string]rows.Event, error) {
	if ids == nil {
		ids = []string{}
	}
	found, err := store.Collect[rows.Event](ctx, tx, lockEvents, pgx.NamedArgs{"ids": ids})
	if err != nil {
		return nil, err
	}
	locked := make(map[string]rows.Event, len(found))
	for _, event := range found {
		locked[event.EventID] = event
	}
	return locked, nil
}

func LockSurvivor(ctx context.Context, tx store.Tx, eventID string) (rows.Event, error) {
	for {
		id, found, err := store.One[string](ctx, tx, survivorOf, pgx.NamedArgs{"id": eventID})
		if err != nil {
			return rows.Event{}, err
		}
		if !found {
			return rows.Event{}, missing("evt.events", eventID)
		}
		var event rows.Event
		err = tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			locked, err := Lock(ctx, tx, id)
			if event = locked[id]; err == nil && event.MergedInto != nil {
				return errMergedMeanwhile
			}
			return err
		})
		if !errors.Is(err, errMergedMeanwhile) {
			return event, err
		}
	}
}

func Get(ctx context.Context, q store.Querier, eventID string) (*rows.Event, error) {
	return optional[rows.Event](ctx, q, getEvent, pgx.NamedArgs{"id": eventID})
}

func optional[T any](ctx context.Context, q store.Querier, sql string, args pgx.NamedArgs) (*T, error) {
	row, found, err := store.One[T](ctx, q, sql, args)
	if err != nil || !found {
		return nil, err
	}
	return &row, nil
}

func Load(ctx context.Context, q store.Querier, eventID string) (Snapshot, error) {
	whole, ok := q.(*store.Store)
	if !ok {
		return load(ctx, q, eventID)
	}
	var snapshot Snapshot
	err := whole.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY"); err != nil {
			return err
		}
		var err error
		snapshot, err = load(ctx, tx, eventID)
		return err
	})
	return snapshot, err
}

func load(ctx context.Context, q store.Querier, eventID string) (Snapshot, error) {
	event, err := Get(ctx, q, eventID)
	if err != nil {
		return Snapshot{}, err
	}
	if event == nil {
		return Snapshot{}, missing("evt.events", eventID)
	}
	snapshot := Snapshot{Event: *event}
	if snapshot.Articles, err = newsdb.EventItems(ctx, q, eventID); err != nil {
		return Snapshot{}, err
	}
	if snapshot.Decisions, err = Decisions(ctx, q, eventID); err != nil {
		return Snapshot{}, err
	}
	snapshot.Milestones, err = store.Collect[rows.Milestone](ctx, q, milestonesOfEvent, pgx.NamedArgs{"event": eventID})
	return snapshot, err
}

func Create(ctx context.Context, tx store.Tx, e rows.Event) error {
	_, err := store.Affected(ctx, tx, createEvent, cleaned(pgx.NamedArgs{
		"id": e.EventID, "statement": e.Statement, "token_ids": append([]string{}, e.TokenIDs...),
		"entities": append([]rows.Entity{}, e.Entities...), "lifecycle": string(e.Lifecycle), "merged_into": e.MergedInto,
		"known_at": e.KnownAt, "last_news_at": e.LastNewsAt,
	}))
	return err
}

func Describe(ctx context.Context, tx store.Tx, eventID, statement string, tokenIDs []string) error {
	return change(ctx, tx, eventID, describeEvent, pgx.NamedArgs{
		"id": eventID, "statement": statement, "token_ids": tokenIDs,
	})
}

func FreshNews(ctx context.Context, tx store.Tx, eventID string, now time.Time) error {
	return change(ctx, tx, eventID, freshNews, pgx.NamedArgs{"id": eventID, "now": now})
}

func change(ctx context.Context, tx store.Tx, eventID, sql string, args pgx.NamedArgs) error {
	changed, err := store.Affected(ctx, tx, sql, cleaned(args))
	if err != nil || changed > 0 {
		return err
	}
	stored, err := Get(ctx, tx, eventID)
	if err != nil {
		return err
	}
	if stored == nil {
		return missing("evt.events", eventID)
	}
	return ErrMerged
}
