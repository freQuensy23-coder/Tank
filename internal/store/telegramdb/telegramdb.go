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
	LaneAlerts Lane = "alerts"
	LaneOps    Lane = "ops"
	LaneRest   Lane = "rest"
)

const (
	unthreadedColumns = `m.id, m.direction, m.kind, m.dedup_key, m.chat_id, m.message_id, m.event_id, m.decision_id,
  m.item_id, m.session_id, m.sheet_id, m.content, m.status, m.wanted_rev, m.sent_rev, m.attempts, m.next_attempt_at,
  m.error, m.created_at, m.sent_at`
	columns = unthreadedColumns + `, m.reply_to`

	selectSQL = `SELECT ` + columns + ` FROM tank.telegram_messages m `

	getSQL       = selectSQL + `WHERE m.id = @id`
	byMessageSQL = selectSQL + `WHERE m.chat_id = @chat AND m.message_id = @message`
	byKeySQL     = selectSQL + `WHERE m.dedup_key = @key`

	setContentSQL = `UPDATE tank.telegram_messages SET content = @content WHERE id = @id`
)

var firstAlertSQL = store.StoryOf("@event::text") + selectSQL + `JOIN story s ON s.event_id = m.event_id
WHERE m.kind = 'ALERT' AND m.status = 'SENT' ORDER BY m.sent_at, m.id LIMIT 1`

func Get(ctx context.Context, q store.Querier, id int64) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, getSQL, pgx.NamedArgs{"id": id})
}

func ByMessage(ctx context.Context, q store.Querier, chatID, messageID int64) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, byMessageSQL, pgx.NamedArgs{"chat": chatID, "message": messageID})
}

func ByKey(ctx context.Context, q store.Querier, dedupKey string) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, byKeySQL, pgx.NamedArgs{"key": store.CleanText(dedupKey)})
}

func FirstAlert(ctx context.Context, q store.Querier, eventID string) (*rows.TelegramMessage, error) {
	return single[rows.TelegramMessage](ctx, q, firstAlertSQL, pgx.NamedArgs{"event": eventID})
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
