//go:build integration

package agentdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var now = testkit.Now()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func exec(t *testing.T, q store.Querier, sql string, args ...any) {
	t.Helper()
	_, err := q.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func text(t *testing.T, q store.Querier, sql string) string {
	t.Helper()
	value, _, err := store.One[string](testkit.Context(t), q, sql, nil)
	must(t, err)
	return value
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func refused(t *testing.T, s *store.Store, kind, constraint string, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	err := s.InTx(testkit.Context(t), fn)
	var kinded fault.Kinded
	if !errors.As(err, &kinded) || kinded.ErrorKind() != kind || !strings.Contains(err.Error(), constraint) {
		t.Fatalf("got error %v, want %s with %q", err, kind, constraint)
	}
}

func addEvent(t *testing.T, s *store.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
VALUES ($1, 'x', 'OPEN', $2, $2) ON CONFLICT DO NOTHING`, id, now)
	}
}

func openSession(id, event string) rows.Session {
	return rows.Session{
		SessionID: id, EventID: event, Status: rows.SessionOpen, OpenedAt: now, LastInputAt: now, Model: "m", PromptVersion: "p",
	}
}

func addSession(t *testing.T, s *store.Store, sessions ...rows.Session) {
	t.Helper()
	for _, session := range sessions {
		addEvent(t, s, session.EventID)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, session := range sessions {
			if err := agentdb.AddSession(ctx, tx, session); err != nil {
				return err
			}
		}
		return nil
	})
}

func addItem(t *testing.T, s *store.Store, session string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id)
VALUES ($1, 'S14', $1, $2, 'WITH_AGENT', $3)`, id, now, session)
	}
}

func input(session, key string, priority int16, age time.Duration) rows.Message {
	return rows.Message{
		SessionID: session, Kind: rows.MessageInput, DedupKey: &key, Priority: priority,
		Content: json.RawMessage(`{"payload":{"key":"` + key + `"}}`), CreatedAt: now.Add(-age),
	}
}

func addInput(t *testing.T, s *store.Store, inputs ...rows.Message) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, m := range inputs {
			added, err := agentdb.AddInput(ctx, tx, m)
			if err != nil {
				return err
			}
			if !added {
				t.Errorf("%s was not added", *m.DedupKey)
			}
		}
		return nil
	})
}

func appendMessage(t *testing.T, s *store.Store, m rows.Message) int32 {
	t.Helper()
	var seq int32
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		seq, err = agentdb.Append(ctx, tx, m)
		return err
	})
	return seq
}

func waiting(t *testing.T, s *store.Store, session string) []rows.Message {
	t.Helper()
	found, err := agentdb.Waiting(testkit.Context(t), s, session)
	must(t, err)
	return found
}

func takeKey(t *testing.T, s *store.Store, session, key string) rows.Message {
	t.Helper()
	for _, m := range waiting(t, s, session) {
		if *m.DedupKey != key {
			continue
		}
		var taken *rows.Message
		inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			taken, err = agentdb.Take(ctx, tx, m.ID, m.Content)
			return err
		})
		return *taken
	}
	t.Fatalf("%s does not wait in %s", key, session)
	return rows.Message{}
}

func keys(messages []rows.Message) string {
	out := make([]string, len(messages))
	for i, m := range messages {
		out[i] = *m.DedupKey
	}
	return strings.Join(out, " ")
}

func assistant(session string, at time.Time) rows.Message {
	return rows.Message{
		SessionID: session, Kind: rows.MessageAssistant, Content: json.RawMessage(`{}`),
		TokensIn: ptr(int32(5)), TokensOut: ptr(int32(7)), CreatedAt: at,
	}
}

func result(session, call, tool string, status rows.ToolStatus, content string, at time.Time) rows.Message {
	return rows.Message{
		SessionID: session, Kind: rows.MessageToolResult, CallID: &call, Tool: &tool, ToolStatus: &status,
		Content: json.RawMessage(content), CreatedAt: at,
	}
}

func seqs(messages []rows.Message) string {
	out := make([]string, len(messages))
	for i, m := range messages {
		out[i] = string(m.Kind) + strconv.Itoa(int(*m.Seq))
	}
	return strings.Join(out, " ")
}

func waitForLock(t *testing.T, s *store.Store) {
	t.Helper()
	testkit.Eventually(t, time.Minute, func() bool {
		n, _, err := store.One[int](testkit.Context(t), s, `SELECT count(*) FROM pg_locks WHERE NOT granted
  AND pid IN (SELECT pid FROM pg_stat_activity WHERE datname = current_database())`, pgx.NamedArgs{})
		must(t, err)
		return n > 0
	})
}
