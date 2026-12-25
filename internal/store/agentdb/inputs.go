package agentdb

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	messageColumns = `id, session_id, seq, kind, dedup_key, priority, call_id, tool, tool_status, content,
  replaces_to, tokens_in, tokens_out, created_at`

	addInputSQL = `INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at)
VALUES (@session, 'INPUT', @key, @priority, @content, @created)
ON CONFLICT (session_id, dedup_key) DO NOTHING`

	waitingSQL = `SELECT ` + messageColumns + ` FROM tank.agent_messages
WHERE session_id = @session AND seq IS NULL ORDER BY priority, id`

	takeSQL = `WITH taken AS (
  DELETE FROM tank.agent_messages WHERE id = @id AND seq IS NULL
  RETURNING session_id, kind, dedup_key, priority, created_at)
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content, created_at)
SELECT t.session_id, (SELECT coalesce(max(m.seq), 0) + 1 FROM tank.agent_messages m WHERE m.session_id = t.session_id),
  t.kind, t.dedup_key, t.priority, @content::json, t.created_at
FROM taken t
RETURNING ` + messageColumns

	moveWaitingSQL = `WITH moved AS (
  DELETE FROM tank.agent_messages WHERE session_id = @from AND seq IS NULL AND dedup_key !~ @kept
  RETURNING id, kind, dedup_key, priority, content, created_at),
parts AS (
  SELECT m.*, CASE WHEN dedup_key LIKE 'item:%' THEN split_part(dedup_key, ':', 2) END AS item_id FROM moved m),
keyed AS (
  SELECT p.*, CASE WHEN item_id IS NOT NULL
      AND EXISTS (SELECT 1 FROM tank.agent_messages t WHERE t.session_id = @to AND t.dedup_key = p.dedup_key)
    THEN 'item:' || item_id || ':' || (
      SELECT 1 + max(CASE WHEN t.dedup_key = 'item:' || item_id THEN 0 ELSE split_part(t.dedup_key, ':', 3)::int END)
      FROM tank.agent_messages t
      WHERE t.session_id = @to AND (t.dedup_key = 'item:' || item_id OR starts_with(t.dedup_key, 'item:' || item_id || ':')))
    ELSE dedup_key END AS new_key
  FROM parts p),
put AS (
  INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at)
  SELECT @to, kind, new_key, priority, content, created_at FROM keyed ORDER BY id
  ON CONFLICT (session_id, dedup_key) DO NOTHING
  RETURNING ` + messageColumns + `),
followed AS (
  UPDATE tank.items i SET session_id = @to FROM keyed k JOIN put ON put.dedup_key = k.new_key
  WHERE i.item_id = k.item_id AND i.session_id = @from)
SELECT ` + messageColumns + ` FROM put ORDER BY id`

	dropUnmovedSQL = `DELETE FROM tank.agent_messages WHERE session_id = @session AND seq IS NULL AND dedup_key ~ @dropped`

	dropKeysSQL = `DELETE FROM tank.agent_messages WHERE seq IS NULL AND starts_with(dedup_key, @prefix::text)`

	urgentSQL = `SELECT EXISTS (SELECT 1 FROM tank.agent_messages
  WHERE session_id = @session AND seq IS NULL AND priority < @below::smallint)`

	hasInputSQL = `SELECT EXISTS (SELECT 1 FROM tank.agent_messages WHERE kind = 'INPUT' AND dedup_key = @key)`

	dropWaitingSQL = `WITH dropped AS (
  DELETE FROM tank.agent_messages WHERE session_id = @session AND seq IS NULL RETURNING ` + messageColumns + `)
SELECT ` + messageColumns + ` FROM dropped ORDER BY id`

	analysisNumberSQL = `SELECT coalesce(1 + max(CASE WHEN dedup_key = 'item:' || @item::text THEN 0
    ELSE substr(dedup_key, length('item:' || @item::text || ':') + 1)::int END), 0)
FROM tank.agent_messages
WHERE session_id = @session AND kind = 'INPUT'
  AND (dedup_key = 'item:' || @item::text OR starts_with(dedup_key, 'item:' || @item::text || ':'))`
)

var (
	keptKeys = map[MoveReason]string{
		MoveMerge:   "^(telegram|reminder):",
		MoveFailure: "^reminder:",
	}
	droppedKeys = map[MoveReason]string{
		MoveMerge:   "^(research|wake):",
		MoveFailure: "^reminder:",
	}
)

func AddInput(ctx context.Context, tx store.Tx, m rows.Message) (added bool, err error) {
	changed, err := store.Affected(ctx, tx, addInputSQL, pgx.NamedArgs{
		"session": m.SessionID, "key": m.DedupKey, "priority": m.Priority, "content": m.Content, "created": m.CreatedAt,
	})
	return changed == 1, err
}

func Waiting(ctx context.Context, q store.Querier, sessionID string) ([]rows.Message, error) {
	return store.Collect[rows.Message](ctx, q, waitingSQL, pgx.NamedArgs{"session": sessionID})
}

func Take(ctx context.Context, tx store.Tx, messageID int64, content json.RawMessage) (*rows.Message, error) {
	return single[rows.Message](ctx, tx, takeSQL, pgx.NamedArgs{"id": messageID, "content": content})
}

func MoveWaiting(ctx context.Context, tx store.Tx, from, to string, why MoveReason) (moved []rows.Message, err error) {
	if _, err := store.Affected(ctx, tx, dropUnmovedSQL, pgx.NamedArgs{"session": from, "dropped": droppedKeys[why]}); err != nil {
		return nil, err
	}
	return store.Collect[rows.Message](ctx, tx, moveWaitingSQL, pgx.NamedArgs{"from": from, "to": to, "kept": keptKeys[why]})
}

func DropWaiting(ctx context.Context, tx store.Tx, sessionID string) (dropped []rows.Message, err error) {
	return store.Collect[rows.Message](ctx, tx, dropWaitingSQL, pgx.NamedArgs{"session": sessionID})
}

func DropWaitingKeys(ctx context.Context, tx store.Tx, prefix string) error {
	_, err := store.Affected(ctx, tx, dropKeysSQL, pgx.NamedArgs{"prefix": prefix})
	return err
}

func UrgentWaiting(ctx context.Context, q store.Querier, sessionID string, below int16) (bool, error) {
	urgent, _, err := store.One[bool](ctx, q, urgentSQL,
		pgx.NamedArgs{"session": sessionID, "below": below})
	return urgent, err
}

func HasInput(ctx context.Context, q store.Querier, key string) (bool, error) {
	found, _, err := store.One[bool](ctx, q, hasInputSQL, pgx.NamedArgs{"key": key})
	return found, err
}

func AnalysisNumber(ctx context.Context, q store.Querier, sessionID, itemID string) (int, error) {
	number, _, err := store.One[int](ctx, q, analysisNumberSQL, pgx.NamedArgs{"session": sessionID, "item": itemID})
	return number, err
}
