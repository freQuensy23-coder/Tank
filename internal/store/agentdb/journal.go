package agentdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	appendSQL = `INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, call_id, tool, tool_status,
  content, replaces_to, tokens_in, tokens_out, created_at)
VALUES (@session, (SELECT coalesce(max(seq), 0) + 1 FROM tank.agent_messages WHERE session_id = @session),
  @kind, @key, @priority, @call, @tool, @tool_status, @content, @replaces_to, @tokens_in, @tokens_out, @created)
ON CONFLICT (session_id, seq) DO NOTHING RETURNING seq`

	viewSQL = `WITH s AS (
  SELECT seq, replaces_to FROM tank.agent_messages
  WHERE session_id = @session AND kind = 'SUMMARY' ORDER BY seq DESC LIMIT 1)
SELECT ` + messageColumns + ` FROM tank.agent_messages
WHERE session_id = @session AND seq IS NOT NULL
  AND (seq = (SELECT s.seq FROM s) OR (kind <> 'SUMMARY' AND seq > coalesce((SELECT s.replaces_to FROM s), 0)))
ORDER BY kind = 'SUMMARY' DESC, seq`

	resultSQL = `SELECT ` + messageColumns + ` FROM tank.agent_messages
WHERE session_id = @session AND call_id = @call AND kind = 'TOOL_RESULT'`

	lastResultSQL = `SELECT ` + messageColumns + ` FROM tank.agent_messages
WHERE session_id = ANY(@sessions) AND kind = 'TOOL_RESULT' AND tool = @tool
  AND (cardinality(@statuses::text[]) = 0 OR tool_status = ANY(@statuses::text[]))
ORDER BY created_at DESC, id DESC LIMIT 1`

	refusalsSQL = `SELECT tool, tool_status AS status, content, created_at AS at FROM tank.agent_messages
WHERE session_id = @session AND kind = 'TOOL_RESULT' AND seq > @after AND tool_status <> 'OK' ORDER BY seq`

	deleteOldSQL = `DELETE FROM tank.agent_messages WHERE id IN (
  SELECT m.id FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
  WHERE s.status = 'CLOSED' AND s.closed_at < @before::timestamptz LIMIT @n)`
)

func Append(ctx context.Context, tx store.Tx, m rows.Message) (seq int32, err error) {
	args := pgx.NamedArgs{
		"session": m.SessionID, "kind": string(m.Kind), "key": m.DedupKey, "priority": m.Priority,
		"call": clean(m.CallID), "tool": clean(m.Tool), "tool_status": (*string)(m.ToolStatus), "content": m.Content,
		"replaces_to": m.ReplacesTo, "tokens_in": m.TokensIn, "tokens_out": m.TokensOut, "created": m.CreatedAt,
	}
	for {
		seq, placed, err := store.One[int32](ctx, tx, appendSQL, args)
		if err != nil || placed {
			return seq, err
		}
	}
}

func View(ctx context.Context, q store.Querier, sessionID string) ([]rows.Message, error) {
	return store.Collect[rows.Message](ctx, q, viewSQL, pgx.NamedArgs{"session": sessionID})
}

func Result(ctx context.Context, q store.Querier, sessionID, callID string) (*rows.Message, error) {
	return single[rows.Message](ctx, q, resultSQL, pgx.NamedArgs{"session": sessionID, "call": store.CleanText(callID)})
}

func LastResult(ctx context.Context, q store.Querier, sessionIDs []string, tool string, statuses ...rows.ToolStatus) (*rows.Message, error) {
	wanted := make([]string, len(statuses))
	for i, status := range statuses {
		wanted[i] = string(status)
	}
	return single[rows.Message](ctx, q, lastResultSQL, pgx.NamedArgs{"sessions": sessionIDs, "tool": tool, "statuses": wanted})
}

func Refusals(ctx context.Context, q store.Querier, sessionID string, afterSeq int32) ([]Refusal, error) {
	return store.Collect[Refusal](ctx, q, refusalsSQL, pgx.NamedArgs{"session": sessionID, "after": afterSeq})
}

func DeleteOld(ctx context.Context, q store.Querier, closedBefore time.Time, n int) (int64, error) {
	return store.Affected(ctx, q, deleteOldSQL, pgx.NamedArgs{"before": closedBefore, "n": max(n, 0)})
}
