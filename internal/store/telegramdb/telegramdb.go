package telegramdb

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Lane string

const (
	LaneCards Lane = "cards"
	LaneOps   Lane = "ops"
	LaneRest  Lane = "rest"
)

const (
	unthreadedColumns = `m.id, m.direction, m.kind, m.dedup_key, m.chat_id, m.message_id, m.event_id, m.card_version,
  m.item_id, m.session_id, m.sheet_id, m.content, m.status, m.wanted_rev, m.sent_rev, m.attempts, m.next_attempt_at,
  m.error, m.created_at, m.sent_at`
	columns = unthreadedColumns + `, m.reply_to`

	selectSQL = `SELECT ` + columns + ` FROM tank.telegram_messages m `

	getSQL       = selectSQL + `WHERE m.id = @id`
	byMessageSQL = selectSQL + `WHERE m.chat_id = @chat AND m.message_id = @message`
	byKeySQL     = selectSQL + `WHERE m.dedup_key = @key`

	cardMessagesSQL = `SELECT ` + columns + ` FROM tank.cards c
JOIN tank.telegram_messages m ON m.dedup_key = 'card:' || c.event_id || ':' || c.version
WHERE c.event_id = @event ORDER BY c.version`

	threadCardSQL = `WITH RECURSIVE story AS (
  SELECT @event::text AS event_id, 0 AS depth
  UNION ALL
  SELECT e.event_id, s.depth + 1 FROM tank.events e JOIN story s ON e.merged_into = s.event_id)
` + selectSQL + `JOIN story s ON s.event_id = m.event_id
WHERE m.direction = 'OUT' AND m.kind = 'CARD' AND m.status = 'SENT'
ORDER BY s.depth, m.sent_at, m.id LIMIT 1`

	gradedAnswerSQL = selectSQL + `WHERE m.direction = 'OUT' AND m.kind = 'ANSWER' AND m.event_id = @event AND m.status IN ('PENDING', 'SENT')
  AND m.content->>'class' <> ''
ORDER BY m.id DESC LIMIT 1`

	toldClassSQL = `WITH RECURSIVE story AS (
  SELECT @event::text AS event_id
  UNION
  SELECT e.event_id FROM tank.events e JOIN story s ON e.merged_into = s.event_id)
SELECT coalesce(c.class, m.content->>'class') FROM tank.telegram_messages m
JOIN story s ON s.event_id = m.event_id
LEFT JOIN tank.cards c ON m.kind = 'CARD' AND c.event_id = m.event_id AND c.version = m.card_version
WHERE m.direction = 'OUT' AND m.kind IN ('CARD', 'ANSWER') AND m.status IN ('PENDING', 'SENT')
  AND coalesce(c.class, m.content->>'class', '') <> ''
ORDER BY m.id DESC LIMIT 1`

	setContentSQL = `UPDATE tank.telegram_messages SET content = @content WHERE id = @id`
)

func Get(ctx context.Context, q store.Querier, id int64) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, getSQL, pgx.NamedArgs{"id": id})
}

func ByMessage(ctx context.Context, q store.Querier, chatID, messageID int64) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, byMessageSQL, pgx.NamedArgs{"chat": chatID, "message": messageID})
}

func ByKey(ctx context.Context, q store.Querier, dedupKey string) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, byKeySQL, pgx.NamedArgs{"key": store.CleanText(dedupKey)})
}

func CardMessages(ctx context.Context, q store.Querier, eventID string) ([]rows.TelegramMessage, error) {
	return store.Collect[rows.TelegramMessage](ctx, q, cardMessagesSQL, pgx.NamedArgs{"event": eventID})
}

func ThreadCard(ctx context.Context, q store.Querier, eventID string) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, threadCardSQL, pgx.NamedArgs{"event": eventID})
}

func GradedAnswer(ctx context.Context, q store.Querier, eventID string) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, gradedAnswerSQL, pgx.NamedArgs{"event": eventID})
}

func ToldClass(ctx context.Context, q store.Querier, eventID string) (rows.EventClass, error) {
	class, _, err := store.One[string](ctx, q, toldClassSQL, pgx.NamedArgs{"event": eventID})
	return rows.EventClass(class), err
}

func SetContent(ctx context.Context, tx store.Tx, id int64, content json.RawMessage) error {
	_, err := store.Affected(ctx, tx, setContentSQL, pgx.NamedArgs{"id": id, "content": cleanJSON(content)})
	return err
}

func single[T any](ctx context.Context, q store.Querier, sql string, args pgx.NamedArgs) (*T, error) {
	row, found, err := store.One[T](ctx, q, sql, args)
	if err != nil || !found {
		return nil, err
	}
	return &row, nil
}

func cleanJSON(content json.RawMessage) any {
	if len(content) == 0 {
		return nil
	}
	return json.RawMessage(store.CleanJSON(content))
}
