//go:build integration

package plan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	session = "SES-1"
	event   = "EVT-00000000000000000000000001"
	other   = "EVT-00000000000000000000000002"
	foreign = "CND-X"
	token   = "uniswap:UNI"
)

type world struct {
	t     *testing.T
	store *store.Store
	clock *clock.Fake
	set   *plan.Set
	tools *eventtools.Dispatcher
	calls int
}

type sheets struct {
	contracts.TokenSheets
	asked []contracts.ToolCall
}

func (s *sheets) Propose(
	_ context.Context, _ store.Tx, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	s.asked = append(s.asked, call)
	return record.Record{"status": "PENDING_HUMAN_APPROVAL", "token_id": args["token_id"], "applied": false}, nil
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: testkit.Postgres(t), clock: testkit.Clock()}
	gen := testkit.Generation(t)
	w.set = newSet(t, gen, w.clock, &sheets{})
	w.tools = newTools(t, w.store, gen, w.set)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{event, other} {
			if err := eventsdb.Insert(ctx, tx, rows.Event{
				EventID: id, Statement: "x", Lifecycle: rows.LifecycleOpen, Stage: "LIVE", Certainty: "HIGH",
				KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
			}); err != nil {
				return err
			}
		}
		bound := event
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: session, EventID: &bound, Status: rows.SessionOpen, OpenedAt: testkit.Now(),
			LastInputAt: testkit.Now(), Model: "model", PromptVersion: "prompt",
		})
	}))
	w.deliver(event)
	return w
}

func (w *world) deliver(eventID string) {
	w.t.Helper()
	w.execute(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate,
  build, created_at)
VALUES ($1, 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', false, 'b', $2)`, eventID, testkit.Now())
	w.execute(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version,
  status, created_at, sent_at)
VALUES ('OUT', 'CARD', 'card:' || $1::text || ':1', -1001, 100, $1, 1, 'SENT', $2, $2)`, eventID, testkit.Now())
}

func (w *world) undeliver() {
	w.t.Helper()
	admin := testkit.Admin(w.t, w.store)
	for _, table := range []string{"tank.telegram_messages", "tank.cards"} {
		_, err := admin.Exec(testkit.Context(w.t), "DELETE FROM "+table)
		must(w.t, err)
	}
}

func newSet(t *testing.T, gen *config.Generation, now clock.Clock, edits contracts.TokenSheets) *plan.Set {
	t.Helper()
	set, err := plan.New(plan.Deps{Gen: gen, Clock: now, IDs: clock.NewSeqIDs(), TokenSheets: edits})
	must(t, err)
	return set
}

func newTools(t *testing.T, s *store.Store, gen *config.Generation, set *plan.Set) *eventtools.Dispatcher {
	t.Helper()
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	tools, err := eventtools.New(eventtools.Deps{
		Store: s, Contract: contract, Sets: []contracts.ToolSet{set}, Secrets: &redact.Set{},
		Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	return tools
}

func write(c contracts.ToolCall) contracts.ResultWriter {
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

func (w *world) prepare(tool string, args any) func() (contracts.ToolResult, error) {
	w.t.Helper()
	raw, err := record.Canonical(args)
	must(w.t, err)
	w.calls++
	call := contracts.ToolCall{
		Tool: tool, SessionID: session, CallID: fmt.Sprintf("call-%d", w.calls), CalledAt: w.clock.Now(),
		Raw: json.RawMessage(raw),
	}
	ctx := testkit.Context(w.t)
	return func() (contracts.ToolResult, error) { return w.tools.Dispatch(ctx, call, write(call)) }
}

func (w *world) dispatch(tool string, args any) contracts.ToolResult {
	w.t.Helper()
	result, err := w.prepare(tool, args)()
	must(w.t, err)
	return result
}

func (w *world) accepted(tool string, args any) record.Record {
	w.t.Helper()
	result := w.dispatch(tool, args)
	if result.Status != rows.ToolOK {
		w.t.Fatalf("%s %s", result.Status, result.Text)
	}
	var shown record.Record
	must(w.t, json.Unmarshal([]byte(result.Text), &shown))
	return shown
}

func (w *world) refused(want, tool string, args any) {
	w.t.Helper()
	if result := w.dispatch(tool, args); result.Status == rows.ToolOK || result.Reason != want {
		w.t.Fatalf("%s %q %s, want %q", result.Status, result.Reason, result.Text, want)
	}
}

func (w *world) execute(sql string, args ...any) {
	w.t.Helper()
	_, err := w.store.Exec(testkit.Context(w.t), sql, args...)
	must(w.t, err)
}

func (w *world) snapshot() eventsdb.Snapshot {
	w.t.Helper()
	found, err := eventsdb.Load(testkit.Context(w.t), w.store, event)
	must(w.t, err)
	return found
}

func (w *world) watches(kinds ...rows.WatchKind) []rows.Watch {
	w.t.Helper()
	var found []rows.Watch
	for _, watch := range w.snapshot().Watches {
		for _, kind := range kinds {
			if watch.Kind == kind {
				found = append(found, watch)
			}
		}
	}
	return found
}

func (w *world) rules() []rows.Watch {
	w.t.Helper()
	return w.watches(rows.WatchMetric, rows.WatchReview)
}

func (w *world) next() any {
	w.t.Helper()
	return eventdom.EventView(w.snapshot(), eventdom.Derived{})["next_milestone"]
}

func (w *world) add(watch rows.Watch) {
	w.t.Helper()
	must(w.t, w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, watch)
	}))
}

func (w *world) waiting() bool {
	n, _, err := store.One[int64](testkit.Context(w.t), w.store, `SELECT count(*) FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock'`, nil)
	return err == nil && n > 0
}

func leaf(value any) record.Record {
	return record.Record{"metric": "deriv.native_oi_chg_pct", "op": ">", "value": value}
}

func arm(conditions ...any) record.Record {
	return record.Record{"action": "ARM", "token_id": token, "conditions": conditions}
}

func review(at time.Time, question string) record.Record {
	return record.Record{"action": "ARM", "review_at": at.Format(time.RFC3339), "review_question": question}
}

func disarm(id string) record.Record { return record.Record{"action": "DISARM", "cond_id": id} }

func milestone(name string, due time.Time, source string) record.Record {
	return record.Record{"milestone": name, "due_at": due.Format(time.RFC3339), "source_id": source}
}
