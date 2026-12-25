package eventsdb

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const openCall = `INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, entry_price,
	invalidation_price, closed_at, closed_by)
VALUES (@id, @event_id, @token_id, @card_version, @opened_at::timestamptz, @entry_price::text::numeric,
	@invalidation_price::text::numeric, @closed_at::timestamptz, @closed_by)
ON CONFLICT DO NOTHING`

func OpenCall(ctx context.Context, tx store.Tx, c rows.Call) (opened bool, err error) {
	args := cleaned(pgx.NamedArgs{
		"id": c.CallID, "event_id": c.EventID, "token_id": c.TokenID, "card_version": c.CardVersion,
		"opened_at": c.OpenedAt, "entry_price": nil, "invalidation_price": nil, "closed_at": c.ClosedAt,
		"closed_by": c.ClosedBy,
	})
	if c.EntryPrice != nil {
		args["entry_price"] = c.EntryPrice.String()
	}
	if c.InvalidationPrice != nil {
		args["invalidation_price"] = c.InvalidationPrice.String()
	}
	added, err := store.Affected(ctx, tx, openCall, args)
	return added == 1, err
}
