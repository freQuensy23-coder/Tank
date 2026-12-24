//go:build integration

package eventtools_test

import (
	"context"
	"encoding/json"
	"fmt"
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

	unbound = "SES-new"

	recorded = `{"is_event": true, "statement": "World product is live", "certainty": "HIGH",
"certainty_reason": "Official launch", "entities": [], "token_ids": [], "freshness": "FRESH", "next_milestone": null,
"event_time": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": null},
"public_at": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": null, "basis": "Primary source"},
"checked_sources": ["https://example.org/launch"], "claims": []}`
	observed = `{"link": "CORROBORATION", "claims": [], "freshness": "FRESH",
"public_at": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": null, "basis": "Source"}}`
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assessed() string {
	dims := map[string]any{}
	for _, name := range []string{
		"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise",
		"implementation",
	} {
		dims[name] = map[string]any{
			"value": nil, "reason": "NOT_SUPPORTED", "rationale": "Judged from the launch", "evidence": []any{},
		}
	}
	raw, _ := json.Marshal(map[string]any{"assessment": map[string]any{
		"dims": dims, "class": "MATERIAL", "impact_horizon": map[string]any{
			"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": []any{}, "time_to_materiality": "Unknown",
			"timing_confidence": "LOW",
		},
	}})
	return string(raw)
}

func event(id string) rows.Event {
	return rows.Event{
		EventID: id, Statement: "World product is live", Lifecycle: rows.LifecycleOpen, Stage: "LIVE", Certainty: "HIGH",
		KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
	}
}

func addEvent(t *testing.T, s *store.Store, id string) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Insert(ctx, tx, event(id))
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

func addSession(t *testing.T, s *store.Store, id string, eventID *string) {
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
	return s
}

func bound(t *testing.T) *store.Store {
	t.Helper()
	s := database(t)
	addEvent(t, s, created)
	addEvent(t, s, earlier)
	addSession(t, s, unbound, pointer(created))
	return s
}

func pointer(s string) *string { return &s }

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
		Tool: tool, SessionID: unbound, ItemID: item, CallID: id, CalledAt: testkit.Now(), Raw: json.RawMessage(raw),
	}
}

func writer(c contracts.ToolCall) contracts.ResultWriter {
	return func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason, Images: r.Images})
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

func recordEvent(id string) contracts.Tool {
	return contracts.Tool{
		Name: "record_event", Lock: contracts.LockSession,
		Handle: func(ctx context.Context, tx store.Tx, c contracts.ToolCall, _ record.Record, _ any) (any, error) {
			if err := eventsdb.Insert(ctx, tx, event(id)); err != nil {
				return nil, err
			}
			locked, err := agentdb.LockSessions(ctx, tx, c.SessionID)
			if err != nil {
				return nil, err
			}
			session, ok := locked[c.SessionID]
			if !ok {
				return nil, fmt.Errorf("no session")
			}
			session.EventID = &id
			return record.Record{"accepted": true, "event_id": id}, agentdb.SaveSession(ctx, tx, session)
		},
	}
}

func setClass(after func(ctx context.Context, tx store.Tx) error) contracts.Tool {
	return contracts.Tool{
		Name: "set_assessment", Lock: contracts.LockEvent,
		Handle: func(ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, _ any) (any, error) {
			class := record.Path(args, "assessment", "class")
			_, err := tx.Exec(ctx, `UPDATE tank.events SET class = $2 WHERE event_id = $1`, c.EventID, class)
			if err == nil && after != nil {
				err = after(ctx, tx)
			}
			return record.Record{"class": class, "event_id": args["event_id"]}, err
		},
	}
}
