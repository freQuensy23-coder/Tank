package telegramdb

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const editPause = 5 * time.Second

const (
	enqueueSQL = `INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, reply_to, event_id, card_version,
  item_id, session_id, sheet_id, content, status, next_attempt_at, created_at)
VALUES ('OUT', @kind, @key, @chat, @reply_to, @event, @version, @item, @session, @sheet, @content, 'PENDING', @due, @created)
ON CONFLICT (dedup_key) DO NOTHING RETURNING id`

	dueCardSQL = `SELECT ` + unthreadedColumns + `, coalesce(m.reply_to, (
    SELECT f.message_id FROM tank.cards c
    JOIN tank.telegram_messages f ON f.dedup_key = 'card:' || c.event_id || ':' || c.version
    WHERE c.event_id = m.event_id AND f.chat_id = m.chat_id AND f.status = 'SENT'
    ORDER BY f.sent_at, f.id LIMIT 1)) AS reply_to
FROM tank.telegram_messages m
WHERE m.direction = 'OUT' AND m.status = 'PENDING' AND m.kind = 'CARD' AND m.next_attempt_at <= @now::timestamptz
  AND NOT EXISTS (
    SELECT 1 FROM tank.telegram_messages p WHERE p.direction = 'OUT' AND p.status = 'PENDING' AND p.kind = 'CARD'
      AND p.event_id = m.event_id AND p.card_version < m.card_version)
ORDER BY m.next_attempt_at, m.id LIMIT 1`

	dueItemSQL = selectSQL + `WHERE m.direction = 'OUT' AND m.status = 'PENDING' AND m.kind = 'ITEM'
  AND m.next_attempt_at <= @now::timestamptz
ORDER BY m.next_attempt_at, m.id LIMIT 1`

	dueRestSQL = `SELECT ` + unthreadedColumns + `, coalesce(m.reply_to, CASE WHEN m.kind = 'ANSWER' THEN (
    SELECT b.message_id FROM tank.telegram_messages b
    WHERE b.dedup_key = 'answer:' || (m.content->>'question') || ':' || ((m.content->>'part')::int - 1)
      AND b.chat_id = m.chat_id) END) AS reply_to
FROM tank.telegram_messages m
WHERE m.direction = 'OUT' AND m.status = 'PENDING' AND m.kind IN ('ANSWER','FILE','NOTICE','SHEET_PROPOSAL')
  AND m.next_attempt_at <= @now::timestamptz
  AND NOT (m.kind = 'ANSWER' AND EXISTS (
    SELECT 1 FROM tank.telegram_messages p WHERE p.direction = 'OUT' AND p.status = 'PENDING' AND p.kind = 'ANSWER' AND p.id < m.id
      AND (p.session_id = m.session_id
        OR regexp_replace(p.dedup_key, '[^:]+$', '') = regexp_replace(m.dedup_key, '[^:]+$', ''))))
ORDER BY m.next_attempt_at, m.id LIMIT 1`

	setSentSQL = `UPDATE tank.telegram_messages SET
  message_id = coalesce(message_id, nullif(@message::bigint, 0)), sent_rev = greatest(sent_rev, @rev::int),
  sent_at = @now::timestamptz, error = NULL,
  attempts = CASE WHEN kind = 'ITEM' THEN 0 ELSE attempts + 1 END,
  status = CASE WHEN kind = 'ITEM' AND wanted_rev > @rev::int THEN 'PENDING' ELSE 'SENT' END,
  next_attempt_at = CASE WHEN kind = 'ITEM' AND wanted_rev > @rev::int
    THEN @now::timestamptz + @pause::interval ELSE next_attempt_at END
WHERE id = @id AND direction = 'OUT' AND (message_id IS NULL OR sent_rev < @rev::int)
RETURNING status`

	setFailedSQL = `UPDATE tank.telegram_messages SET
  error = @error, attempts = CASE WHEN kind = 'ITEM' AND wanted_rev > @rev::int THEN 0 ELSE attempts + 1 END,
  status = CASE WHEN status = 'SUPERSEDED' THEN status
    WHEN kind = 'ITEM' AND wanted_rev > @rev::int THEN 'PENDING'
    WHEN @final::bool OR attempts + 1 >= 5 THEN 'FAILED' ELSE 'PENDING' END,
  next_attempt_at = @now::timestamptz + greatest(@retry_after::float8, 2 ^ attempts) * interval '1 second'
WHERE id = @id AND direction = 'OUT' AND status IN ('PENDING','SUPERSEDED')
RETURNING kind, status`

	failLaterPartsSQL = `UPDATE tank.telegram_messages p SET status = 'FAILED', error = 'PREVIOUS_PART_FAILED'
FROM tank.telegram_messages f
WHERE f.id = @id AND p.direction = 'OUT' AND p.kind = 'ANSWER' AND p.status = 'PENDING' AND p.id > f.id
  AND regexp_replace(p.dedup_key, '[^:]+$', '') = regexp_replace(f.dedup_key, '[^:]+$', '')`

	statusSQL = `SELECT status FROM tank.telegram_messages WHERE id = @id`

	supersedeSQL = `UPDATE tank.telegram_messages m SET status = 'SUPERSEDED' FROM tank.cards c
WHERE c.event_id = m.event_id AND c.version = m.card_version AND m.direction = 'OUT' AND m.kind = 'CARD'
  AND m.status = 'PENDING' AND m.event_id = @event AND m.card_version < @version
  AND c.kind IN ('UPDATE','PRELIMINARY') AND NOT c.immediate
RETURNING m.card_version`

	holdSQL = `UPDATE tank.telegram_messages m SET next_attempt_at = greatest(m.next_attempt_at, @until::timestamptz)
FROM tank.cards c
WHERE c.event_id = m.event_id AND c.version = m.card_version AND m.direction = 'OUT' AND m.kind = 'CARD'
  AND m.status = 'PENDING' AND m.event_id = @event AND c.kind IN ('UPDATE','PRELIMINARY') AND NOT c.immediate`

	touchSQL = `INSERT INTO tank.telegram_messages AS m
  (direction, kind, dedup_key, chat_id, item_id, status, next_attempt_at, created_at)
SELECT 'OUT', 'ITEM', 'item:' || i.item_id, @chat, i.item_id, 'PENDING', @first::timestamptz, @now::timestamptz
FROM tank.items i
WHERE i.item_id = ANY(@items) AND i.status NOT IN ('BASELINE','EVIDENCE','DUPLICATE')
ORDER BY i.item_id COLLATE "C"
ON CONFLICT (dedup_key) DO UPDATE SET wanted_rev = m.wanted_rev + 1, status = 'PENDING',
  attempts = CASE WHEN m.status = 'PENDING' THEN m.attempts ELSE 0 END,
  next_attempt_at = CASE WHEN m.status = 'PENDING' THEN m.next_attempt_at
    ELSE greatest(@now::timestamptz, m.sent_at + @pause::interval) END`
)

var dueSQL = map[Lane]string{LaneCards: dueCardSQL, LaneOps: dueItemSQL, LaneRest: dueRestSQL}

func Enqueue(ctx context.Context, tx store.Tx, m rows.TelegramMessage) (id int64, inserted bool, err error) {
	due := m.NextAttemptAt
	if due.IsZero() {
		due = m.CreatedAt
	}
	id, inserted, err = store.One[int64](ctx, tx, enqueueSQL, pgx.NamedArgs{
		"kind": string(m.Kind), "key": store.CleanText(m.DedupKey), "chat": m.ChatID, "reply_to": m.ReplyTo, "event": m.EventID,
		"version": m.CardVersion, "item": m.ItemID, "session": m.SessionID, "sheet": m.SheetID,
		"content": cleanJSON(m.Content), "due": due, "created": m.CreatedAt,
	})
	if err != nil || inserted {
		return id, inserted, err
	}
	known, err := ByKey(ctx, tx, m.DedupKey)
	if err != nil || known == nil {
		return 0, false, err
	}
	return known.ID, false, nil
}

func Due(ctx context.Context, q store.Querier, lane Lane, now time.Time) (*rows.TelegramMessage, error) {
	statement, ok := dueSQL[lane]
	if !ok {
		return nil, fault.Value("Unknown Telegram lane %s", lane)
	}
	return single[rows.TelegramMessage](ctx, q, statement, pgx.NamedArgs{"now": now})
}

func SetSent(ctx context.Context, tx store.Tx, id, messageID int64, sentRev int32, now time.Time) (first bool, status rows.TelegramStatus, err error) {
	settled, err := single[string](ctx, tx, setSentSQL, pgx.NamedArgs{
		"id": id, "message": messageID, "rev": sentRev, "now": now, "pause": editPause,
	})
	if err != nil {
		return false, "", err
	}
	if settled != nil {
		return true, rows.TelegramStatus(*settled), nil
	}
	status, err = statusOf(ctx, tx, id)
	return false, status, err
}

func SetFailed(ctx context.Context, tx store.Tx, id int64, sentRev int32, reason string, final bool, retryAfter time.Duration, now time.Time) (rows.TelegramStatus, error) {
	type outcome struct {
		Kind   rows.TelegramKind
		Status rows.TelegramStatus
	}
	settled, err := single[outcome](ctx, tx, setFailedSQL, pgx.NamedArgs{
		"id": id, "rev": sentRev, "error": store.CleanText(reason), "final": final,
		"retry_after": retryAfter.Seconds(), "now": now,
	})
	if err != nil {
		return "", err
	}
	if settled == nil {
		return statusOf(ctx, tx, id)
	}
	if settled.Kind == rows.TelegramAnswer && settled.Status == rows.TelegramFailed {
		_, err = store.Affected(ctx, tx, failLaterPartsSQL, pgx.NamedArgs{"id": id})
	}
	return settled.Status, err
}

func statusOf(ctx context.Context, q store.Querier, id int64) (rows.TelegramStatus, error) {
	status, found, err := store.One[string](ctx, q, statusSQL, pgx.NamedArgs{"id": id})
	if err == nil && !found {
		return "", fault.Runtime("Telegram message row %d does not exist", id)
	}
	return rows.TelegramStatus(status), err
}

func Supersede(ctx context.Context, tx store.Tx, eventID string, newVersion int32) ([]int32, error) {
	versions, err := store.Collect[int32](ctx, tx, supersedeSQL, pgx.NamedArgs{"event": eventID, "version": newVersion})
	slices.Sort(versions)
	return versions, err
}

func Hold(ctx context.Context, tx store.Tx, eventID string, until time.Time) error {
	_, err := store.Affected(ctx, tx, holdSQL, pgx.NamedArgs{"event": eventID, "until": until})
	return err
}

func Touch(ctx context.Context, tx store.Tx, itemIDs []string, chatID int64, delay time.Duration, now time.Time) error {
	_, err := store.Affected(ctx, tx, touchSQL, pgx.NamedArgs{
		"items": itemIDs, "chat": chatID, "first": now.Add(delay), "pause": min(delay, editPause), "now": now,
	})
	return err
}
