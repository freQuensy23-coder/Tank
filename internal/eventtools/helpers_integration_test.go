//go:build integration

package eventtools_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	item    = "ITM-00000000000000000000000001"
	created = "EVT-00000000000000000000000001"
	earlier = "EVT-00000000000000000000000002"

	session = "SES-1"

	before = "World product is live"
	after  = "Vote ends"
	date   = `{"milestone": "Vote ends", "due_at": "2026-12-26T00:00:00Z"}`
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func event(id string) rows.Event {
	return rows.Event{
		EventID: id, Statement: before, Lifecycle: rows.LifecycleOpen, KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
	}
}

func addEvent(t *testing.T, s *store.Store, id string) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Create(ctx, tx, event(id))
	}))
}

func merged(t *testing.T, s *store.Store, id, into string) {
	t.Helper()
	execute(t, s, `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, id, into)
}

func execute(t *testing.T, s *store.Store, sql string, args ...any) {
	t.Helper()
	_, err := s.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func addSession(t *testing.T, s *store.Store, id, eventID string) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: id, EventID: eventID, Status: rows.SessionOpen, OpenedAt: testkit.Now(), LastInputAt: testkit.Now(),
			Model: "model", PromptVersion: "prompt",
		})
	}))
}

func database(t *testing.T) *store.Store {
	t.Helper()
	s := testkit.Postgres(t)
	execute(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, title, observed_at, status)
VALUES ($1::text, 'S01', $1::text, 'Launch', $2, 'EVIDENCE')`, item, testkit.Now())
	addEvent(t, s, created)
	addEvent(t, s, earlier)
	addSession(t, s, session, created)
	return s
}

func count(t *testing.T, s *store.Store, sql string) int64 {
	t.Helper()
	n, _, err := store.One[int64](testkit.Context(t), s, sql, nil)
	must(t, err)
	return n
}

func results(t *testing.T, s *store.Store) int64 {
	t.Helper()
	return count(t, s, `SELECT count(*) FROM tank.agent_messages WHERE kind = 'TOOL_RESULT'`)
}

func contract(t *testing.T) eventtools.Contract {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	c, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	return c
}

func with(t *testing.T, s *store.Store, tools ...contracts.Tool) *eventtools.Dispatcher {
	t.Helper()
	return dispatcher(t, eventtools.Deps{Store: s, Contract: contract(t), Sets: []contracts.ToolSet{set(tools)}})
}

func call(tool, id, raw string) contracts.ToolCall {
	return contracts.ToolCall{
		Tool: tool, SessionID: session, ItemID: item, CallID: id, CalledAt: testkit.Now(), Raw: json.RawMessage(raw),
	}
}

func writer(c contracts.ToolCall) contracts.ResultWriter {
	return func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason, Images: r.Images, EndsTurn: r.EndsTurn})
		if err != nil {
			return err
		}
		_, err = agentdb.Append(ctx, tx, rows.Message{
			SessionID: c.SessionID, Kind: rows.MessageToolResult, CallID: &c.CallID, Tool: &c.Tool, ToolStatus: &r.Status,
			Content: content, CreatedAt: testkit.Now(),
		})
		return err
	}
}

func dispatch(t *testing.T, d *eventtools.Dispatcher, c contracts.ToolCall) contracts.ToolResult {
	t.Helper()
	got, err := d.Dispatch(testkit.Context(t), c, writer(c))
	must(t, err)
	return got
}

func rename(then func(ctx context.Context, tx store.Tx) error) contracts.Tool {
	return contracts.Tool{
		Name: "schedule_milestone", Lock: contracts.LockEvent,
		Handle: func(ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, _ any) (any, error) {
			name := record.Str(args, "milestone")
			_, err := tx.Exec(ctx, `UPDATE tank.events SET statement = $2 WHERE event_id = $1`, c.EventID, name)
			if err == nil && then != nil {
				err = then(ctx, tx)
			}
			return record.Record{"statement": name, "event_id": c.EventID}, err
		},
	}
}

func statement(t *testing.T, s *store.Store, id string) string {
	t.Helper()
	found, err := eventsdb.Get(testkit.Context(t), s, id)
	must(t, err)
	return found.Statement
}

func sameStory(target string) string {
	return `{"decision": "DO_NOT_SEND", "reason": "Same facts.", "statement": "x", "same_story_as": "` + target + `"}`
}
