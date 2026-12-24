package eventsdb

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	readingColumns = `reading_id, event_id, item_id, link, public_at, public_precision, public_basis, freshness,
	stage_after, facts, contradictions, created_at`

	readingsOfEvent = `SELECT ` + readingColumns + ` FROM tank.event_items WHERE event_id = @event_id
ORDER BY created_at, reading_id COLLATE "C"`

	insertReading = `INSERT INTO tank.event_items (` + readingColumns + `)
VALUES (@id, @event_id, @item_id, @link, @public_at::timestamptz, @public_precision, @public_basis, @freshness,
	@stage_after, @facts::jsonb, @contradictions::jsonb, @created_at::timestamptz)`

	factOfReading = `SELECT r.event_id, f.v AS fact FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) AS f(v)
WHERE r.reading_id = @reading_id AND f.v ->> 'fact_id' = @fact_id LIMIT 1`

	factOfOldClaim = `SELECT r.event_id, f.v AS fact FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) AS f(v)
WHERE r.facts @> jsonb_build_array(jsonb_build_object('fact_id', @fact_id::text)) AND f.v ->> 'fact_id' = @fact_id
ORDER BY r.created_at, r.reading_id COLLATE "C" LIMIT 1`
)

func AddReading(ctx context.Context, tx store.Tx, r rows.Reading) error {
	var docs documents
	args := cleaned(pgx.NamedArgs{
		"id": r.ReadingID, "event_id": r.EventID, "item_id": r.ItemID, "link": string(r.Link),
		"public_at": r.PublicAt, "public_precision": r.PublicPrecision, "public_basis": r.PublicBasis,
		"freshness": r.Freshness, "stage_after": r.StageAfter, "facts": docs.add(r.Facts),
		"contradictions": docs.add(r.Contradictions), "created_at": r.CreatedAt,
	})
	if docs.err != nil {
		return docs.err
	}
	_, err := store.Affected(ctx, tx, insertReading, args)
	return err
}

func Fact(ctx context.Context, q store.Querier, factID string) (eventID string, fact rows.Fact, found bool, err error) {
	type place struct {
		EventID string
		Fact    rows.Fact
	}
	statement := factOfOldClaim
	args := pgx.NamedArgs{"fact_id": factID}
	if readingID, _, numbered := strings.Cut(factID, "."); numbered {
		statement = factOfReading
		args["reading_id"] = readingID
	}
	row, found, err := store.One[place](ctx, q, statement, args)
	return row.EventID, row.Fact, found, err
}
