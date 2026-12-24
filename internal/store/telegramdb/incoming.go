package telegramdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	receiveSQL = `INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, reply_to, event_id,
  item_id, session_id, content, status, next_attempt_at, created_at)
VALUES ('IN', 'QUESTION', @key, @chat, @message, @reply_to, @event, @item, @session, @content, 'NEW', @due, @created)
ON CONFLICT DO NOTHING RETURNING id`

	receivedSQL = `SELECT id FROM tank.telegram_messages
WHERE dedup_key = @key OR (chat_id = @chat AND message_id = @message) ORDER BY dedup_key = @key DESC LIMIT 1`

	newIncomingSQL = selectSQL + `WHERE m.direction = 'IN' AND m.status = 'NEW'
  AND m.next_attempt_at <= @now::timestamptz AND m.id <> ALL(@busy)
ORDER BY m.id LIMIT @n`

	setIncomingSQL = `UPDATE tank.telegram_messages SET status = @status, session_id = coalesce(@session::text, session_id),
  item_id = coalesce(@item::text, item_id), event_id = coalesce(@event::text, event_id), error = nullif(@error::text, '')
WHERE id = @id AND direction = 'IN' AND status = 'NEW'`

	retryIncomingSQL = `UPDATE tank.telegram_messages
SET attempts = attempts + 1, error = @error, next_attempt_at = @at::timestamptz
WHERE id = @id AND direction = 'IN' AND status = 'NEW' RETURNING attempts`
)

func Receive(ctx context.Context, tx store.Tx, m rows.TelegramMessage) (id int64, inserted bool, err error) {
	due := m.NextAttemptAt
	if due.IsZero() {
		due = m.CreatedAt
	}
	args := pgx.NamedArgs{
		"key": m.DedupKey, "chat": m.ChatID, "message": m.MessageID, "reply_to": m.ReplyTo, "event": m.EventID,
		"item": m.ItemID, "session": m.SessionID, "content": cleanJSON(m.Content), "due": due, "created": m.CreatedAt,
	}
	id, inserted, err = store.One[int64](ctx, tx, receiveSQL, args)
	if err != nil || inserted {
		return id, inserted, err
	}
	id, _, err = store.One[int64](ctx, tx, receivedSQL, args)
	return id, false, err
}

func NewIncoming(ctx context.Context, q store.Querier, now time.Time, busy []int64, n int) ([]rows.TelegramMessage, error) {
	if n <= 0 {
		return nil, nil
	}
	if busy == nil {
		busy = []int64{}
	}
	return store.Collect[rows.TelegramMessage](ctx, q, newIncomingSQL, pgx.NamedArgs{"now": now, "busy": busy, "n": n})
}

func SetIncoming(ctx context.Context, tx store.Tx, id int64, to rows.TelegramStatus, sessionID, itemID, eventID *string, reason string) (changed bool, err error) {
	settled, err := store.Affected(ctx, tx, setIncomingSQL, pgx.NamedArgs{
		"id": id, "status": string(to), "session": sessionID, "item": itemID, "event": eventID, "error": store.CleanText(reason),
	})
	return settled == 1, err
}

func RetryIncoming(ctx context.Context, q store.Querier, id int64, class string, at time.Time) (attempts int16, err error) {
	attempts, _, err = store.One[int16](ctx, q, retryIncomingSQL, pgx.NamedArgs{"id": id, "error": store.CleanText(class), "at": at})
	return attempts, err
}
