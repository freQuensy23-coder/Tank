package eventsdb

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const eventColumns = `event_id, statement, token_ids, entities, lifecycle, merged_into, stage, stage_verified,
	negative_marker, certainty, certainty_reason, freshness, event_time, public_at, public_precision, known_at,
	last_news_at, class, major_at, assessment, beneficiaries, reviews`

const (
	lockEvents = `SELECT ` + eventColumns + ` FROM tank.events WHERE event_id = ANY(@ids::text[])
ORDER BY event_id COLLATE "C" FOR NO KEY UPDATE`

	survivorOf = `WITH RECURSIVE chain AS (
	SELECT event_id, merged_into FROM tank.events WHERE event_id = @id
	UNION
	SELECT e.event_id, e.merged_into FROM tank.events e JOIN chain c ON e.event_id = c.merged_into)
SELECT event_id FROM chain WHERE merged_into IS NULL`

	getEvent = `SELECT ` + eventColumns + ` FROM tank.events WHERE event_id = @id`

	insertEvent = `INSERT INTO tank.events (` + eventColumns + `)
VALUES (@id, @statement, @token_ids::text[], @entities::jsonb, @lifecycle, @merged_into, @stage, @stage_verified,
	@negative_marker, @certainty, @certainty_reason, @freshness, @event_time::timestamptz, @public_at::timestamptz,
	@public_precision, @known_at::timestamptz, @last_news_at::timestamptz, @class, @major_at::timestamptz,
	@assessment::jsonb, @beneficiaries::jsonb, @reviews::jsonb)`

	saveEvent = `UPDATE tank.events SET
	statement = @statement, token_ids = @token_ids::text[], entities = @entities::jsonb, lifecycle = @lifecycle,
	merged_into = @merged_into, stage = @stage, stage_verified = @stage_verified,
	negative_marker = @negative_marker, certainty = @certainty, certainty_reason = @certainty_reason,
	freshness = @freshness, event_time = @event_time::timestamptz, public_at = @public_at::timestamptz,
	public_precision = @public_precision, known_at = LEAST(known_at, @known_at::timestamptz),
	last_news_at = GREATEST(last_news_at, @last_news_at::timestamptz), class = @class,
	major_at = COALESCE(major_at, @major_at::timestamptz), assessment = @assessment::jsonb,
	beneficiaries = @beneficiaries::jsonb
WHERE event_id = @id AND (lifecycle <> 'MERGED' OR (@lifecycle = 'MERGED' AND merged_into = @merged_into))`

	addEventReview = `UPDATE tank.events SET reviews = reviews || jsonb_build_array(@review::jsonb) WHERE event_id = @id`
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
	args := pgx.NamedArgs{"event_id": eventID}
	readings, err := store.Collect[rows.Reading](ctx, q, readingsOfEvent, args)
	if err != nil {
		return Snapshot{}, err
	}
	watches, err := store.Collect[rows.Watch](ctx, q, watchesOfEvent, args)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Event: *event, Readings: readings, Watches: watches}, nil
}

func eventArgs(e rows.Event) (pgx.NamedArgs, error) {
	var docs documents
	args := cleaned(pgx.NamedArgs{
		"id": e.EventID, "statement": e.Statement, "token_ids": e.TokenIDs, "entities": docs.add(e.Entities),
		"lifecycle": string(e.Lifecycle), "merged_into": e.MergedInto, "stage": e.Stage,
		"stage_verified": e.StageVerified, "negative_marker": e.NegativeMarker, "certainty": e.Certainty,
		"certainty_reason": e.CertaintyReason, "freshness": e.Freshness, "event_time": e.EventTime,
		"public_at": e.PublicAt, "public_precision": e.PublicPrecision, "known_at": e.KnownAt,
		"last_news_at": e.LastNewsAt, "class": e.Class, "major_at": e.MajorAt, "assessment": docs.add(e.Assessment),
		"beneficiaries": docs.add(e.Beneficiaries),
	})
	return args, docs.err
}

func Insert(ctx context.Context, tx store.Tx, e rows.Event) error {
	args, err := eventArgs(e)
	if err != nil {
		return err
	}
	var docs documents
	args["reviews"] = docs.add(e.Reviews)
	if docs.err != nil {
		return docs.err
	}
	_, err = store.Affected(ctx, tx, insertEvent, args)
	return err
}

func Save(ctx context.Context, tx store.Tx, e rows.Event) error {
	args, err := eventArgs(e)
	if err != nil {
		return err
	}
	changed, err := store.Affected(ctx, tx, saveEvent, args)
	if err != nil || changed > 0 {
		return err
	}
	stored, err := Get(ctx, tx, e.EventID)
	if err != nil {
		return err
	}
	if stored == nil {
		return missing("evt.events", e.EventID)
	}
	return ErrMerged
}

func AddReview(ctx context.Context, tx store.Tx, eventID string, r rows.Review) error {
	return appendReview(ctx, tx, addEventReview, pgx.NamedArgs{"id": eventID}, r, "evt.events", eventID)
}

func appendReview(ctx context.Context, tx store.Tx, sql string, args pgx.NamedArgs, r rows.Review, table, id string) error {
	var docs documents
	args["review"] = docs.add(r)
	if docs.err != nil {
		return docs.err
	}
	return changedOne(ctx, tx, sql, args, table, id)
}

func changedOne(ctx context.Context, tx store.Tx, sql string, args pgx.NamedArgs, table, id string) error {
	changed, err := store.Affected(ctx, tx, sql, args)
	if err == nil && changed == 0 {
		err = missing(table, id)
	}
	return err
}
