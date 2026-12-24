package eventsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	callColumns = `call_id, event_id, token_id, card_version, opened_at, entry_price, invalidation_price, closed_at,
	closed_by`

	openCalls = `SELECT ` + callColumns + ` FROM tank.calls WHERE event_id = @event_id AND closed_at IS NULL
ORDER BY call_id COLLATE "C"`

	dueCalls = `SELECT ` + callColumns + ` FROM tank.calls
WHERE closed_at IS NULL AND opened_at <= @before::timestamptz ORDER BY event_id COLLATE "C", call_id COLLATE "C"`

	expiredCalls = `SELECT ` + callColumns + ` FROM tank.calls WHERE event_id = @event_id AND closed_by = 'EXPIRED'
ORDER BY call_id COLLATE "C"`

	tellingCards = `SELECT version, created_at FROM tank.cards
WHERE event_id = @event_id AND kind <> 'PRELIMINARY' AND created_at > @after::timestamptz ORDER BY version`

	sentKeys = `SELECT dedup_key FROM tank.telegram_messages WHERE dedup_key = ANY(@keys::text[]) AND status = 'SENT'`

	openCall = `INSERT INTO tank.calls (` + callColumns + `)
VALUES (@id, @event_id, @token_id, @card_version, @opened_at::timestamptz, @entry_price::text::numeric,
	@invalidation_price::text::numeric, @closed_at::timestamptz, @closed_by)
ON CONFLICT DO NOTHING`

	closeCall = `UPDATE tank.calls SET closed_at = @now::timestamptz, closed_by = @by
WHERE event_id = @event_id AND token_id = @token_id AND closed_at IS NULL`
)

func OpenCalls(ctx context.Context, q store.Querier, eventID string) ([]rows.Call, error) {
	return store.Collect[rows.Call](ctx, q, openCalls, pgx.NamedArgs{"event_id": eventID})
}

func DueCalls(ctx context.Context, q store.Querier, openedBefore time.Time) ([]rows.Call, error) {
	return store.Collect[rows.Call](ctx, q, dueCalls, pgx.NamedArgs{"before": openedBefore})
}

func UntoldExpiredCalls(ctx context.Context, q store.Querier, eventID string) ([]rows.Call, error) {
	expired, err := store.Collect[rows.Call](ctx, q, expiredCalls, pgx.NamedArgs{"event_id": eventID})
	if err != nil || len(expired) == 0 {
		return nil, err
	}
	first := *expired[0].ClosedAt
	for _, call := range expired[1:] {
		if call.ClosedAt.Before(first) {
			first = *call.ClosedAt
		}
	}
	told, err := newestSentCard(ctx, q, eventID, first)
	if err != nil || told == nil {
		return expired, err
	}
	var untold []rows.Call
	for _, call := range expired {
		if !told.After(*call.ClosedAt) {
			untold = append(untold, call)
		}
	}
	return untold, nil
}

func newestSentCard(ctx context.Context, q store.Querier, eventID string, after time.Time) (*time.Time, error) {
	type card struct {
		Version   int32
		CreatedAt time.Time
	}
	cards, err := store.Collect[card](ctx, q, tellingCards, pgx.NamedArgs{"event_id": eventID, "after": after})
	if err != nil || len(cards) == 0 {
		return nil, err
	}
	created := make(map[string]time.Time, len(cards))
	keys := make([]string, len(cards))
	for i, c := range cards {
		keys[i] = rows.TelegramKeyCard(eventID, c.Version)
		created[keys[i]] = c.CreatedAt
	}
	sent, err := store.Collect[string](ctx, q, sentKeys, pgx.NamedArgs{"keys": keys})
	if err != nil {
		return nil, err
	}
	var newest *time.Time
	for _, key := range sent {
		if at := created[key]; newest == nil || at.After(*newest) {
			newest = &at
		}
	}
	return newest, nil
}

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

func CloseCall(ctx context.Context, tx store.Tx, eventID, tokenID, by string, now time.Time) (closed bool, err error) {
	changed, err := store.Affected(ctx, tx, closeCall,
		pgx.NamedArgs{"event_id": eventID, "token_id": tokenID, "by": by, "now": now})
	return changed == 1, err
}
