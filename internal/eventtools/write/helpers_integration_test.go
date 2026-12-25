//go:build integration

package write_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/write"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/inbox"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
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
	patience   = 20 * time.Second
	alertsChat = int64(-100)
	opsChat    = int64(-200)
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

type opsCards struct {
	contracts.OpsCards
	mu     sync.Mutex
	marked []string
	fail   error
}

func (o *opsCards) mark(tx store.Tx, kind string, ids ...string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fail != nil {
		return o.fail
	}
	tx.AfterCommit(func(context.Context) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.marked = append(o.marked, kind+" "+strings.Join(ids, ","))
	})
	return nil
}

func (o *opsCards) Items(_ context.Context, tx store.Tx, ids ...string) error {
	return o.mark(tx, "item", ids...)
}

func (o *opsCards) Event(_ context.Context, tx store.Tx, id string) error {
	return o.mark(tx, "event", id)
}

func (o *opsCards) Session(_ context.Context, tx store.Tx, id string) error {
	return o.mark(tx, "session", id)
}

func (o *opsCards) Merged(_ context.Context, tx store.Tx, id string, sessions ...string) error {
	return o.mark(tx, "merged "+id, sessions...)
}

func (o *opsCards) taken() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	marked := strings.Join(o.marked, " | ")
	o.marked = nil
	return marked
}

type world struct {
	t     *testing.T
	env   *testkit.Env
	cards *opsCards
	tools *eventtools.Dispatcher
	set   *write.Set
	calls int
	mu    sync.Mutex
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, env: testkit.NewEnv(t), cards: &opsCards{}}
	names, err := identity.New(identity.Deps{Gen: w.env.Gen})
	must(t, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: w.env.Gen, Identity: names})
	must(t, err)
	box, err := outbox.New(outbox.Deps{Store: w.env.Store, Clock: w.env.Clock})
	must(t, err)
	answers, err := inbox.New(inbox.Deps{
		Store: w.env.Store, Gen: w.env.Gen, Clock: w.env.Clock, Outbox: box, AlertsChat: alertsChat, OpsChat: opsChat,
	})
	must(t, err)
	sessions, err := session.New(session.Deps{
		Store: w.env.Store, Gen: w.env.Gen, Clock: w.env.Clock, IDs: w.env.IDs, OpsCards: w.cards, Prompts: prompts{},
		Answers: answers,
	})
	must(t, err)
	cards, err := publish.New(publish.Deps{
		Gen: w.env.Gen, Clock: w.env.Clock, Outbox: box, AlertsChat: alertsChat, Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	w.set, err = write.New(write.Deps{
		Gen: w.env.Gen, Identity: names, Sessions: sessions, OpsCards: w.cards, Cards: cards,
		Clock: w.env.Clock, IDs: w.env.IDs,
	})
	must(t, err)
	w.tools, err = eventtools.New(eventtools.Deps{
		Store: w.env.Store, Contract: contract, Sets: []contracts.ToolSet{w.set}, Secrets: redact.NewSet(),
		Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	return w
}

type prompts struct{ contracts.Prompts }

func (prompts) Build(context.Context) (contracts.PromptBundle, error) {
	return contracts.PromptBundle{System: "system", Version: "prompt"}, nil
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.env.Store.Exec(w.ctx(), sql, args...)
	must(w.t, err)
}

func (w *world) list(sql string, args ...any) string {
	w.t.Helper()
	named := pgx.NamedArgs{}
	for i := 0; i+1 < len(args); i += 2 {
		named[args[i].(string)] = args[i+1]
	}
	found, err := store.Collect[string](w.ctx(), w.env.Store, sql, named)
	must(w.t, err)
	return strings.Join(found, " | ")
}

const body = "Protocol launches today.\n\nIt pays   fees. It is approved. It is live. It is false. The vote passed."

func (w *world) item(n int, source string) string {
	w.t.Helper()
	id := fmt.Sprintf("ITM-%026d", n)
	w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, title, body, url, observed_at, status)
VALUES ($1::text, $2, $1::text, 'Protocol  launches', $4, 'https://example.org/' || $1::text, $3, 'NEW')`,
		id, source, w.env.Clock.Now(), body)
	return id
}

func (w *world) session(id, itemID string) {
	w.t.Helper()
	must(w.t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: id, Status: rows.SessionOpen, OpenedAt: w.env.Clock.Now(), LastInputAt: w.env.Clock.Now(),
			Model: "model", PromptVersion: "prompt",
		})
	}))
	w.exec(`UPDATE tank.items SET status = 'WITH_AGENT', session_id = $2 WHERE item_id = $1`, itemID, id)
}

func (w *world) call(sessionID, itemID, tool, raw string) contracts.ToolCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	return contracts.ToolCall{
		Tool: tool, SessionID: sessionID, ItemID: itemID, CallID: fmt.Sprint("call-", w.calls),
		CalledAt: w.env.Clock.Now(), Raw: json.RawMessage(raw),
	}
}

func (w *world) dispatch(call contracts.ToolCall) (contracts.ToolResult, error) {
	return w.tools.Dispatch(w.ctx(), call, func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason})
		if err != nil {
			return err
		}
		_, err = agentdb.Append(ctx, tx, rows.Message{
			SessionID: call.SessionID, Kind: rows.MessageToolResult, CallID: &call.CallID, Tool: &call.Tool,
			ToolStatus: &r.Status, Content: content, CreatedAt: w.env.Clock.Now(),
		})
		return err
	})
}

func (w *world) ok(sessionID, itemID, tool, raw string) record.Record {
	w.t.Helper()
	result, err := w.dispatch(w.call(sessionID, itemID, tool, raw))
	must(w.t, err)
	if result.Status != rows.ToolOK {
		w.t.Fatalf("%s: %s %s", tool, result.Status, result.Text)
	}
	value, err := record.Decode([]byte(result.Text))
	must(w.t, err)
	return value.(record.Record)
}

func (w *world) refused(sessionID, itemID, tool, raw, text string) {
	w.t.Helper()
	result, err := w.dispatch(w.call(sessionID, itemID, tool, raw))
	must(w.t, err)
	if result.Status != rows.ToolRefused || !strings.Contains(result.Text, text) {
		w.t.Fatalf("%s: %s %s, want %s", tool, result.Status, result.Text, text)
	}
}

func (w *world) eventOf(sessionID string) string {
	w.t.Helper()
	return w.list(`SELECT event_id FROM tank.agent_sessions WHERE session_id = @id AND event_id IS NOT NULL`, "id", sessionID)
}

func (w *world) load(eventID string) eventsdb.Snapshot {
	w.t.Helper()
	snapshot, err := eventsdb.Load(w.ctx(), w.env.Store, eventID)
	must(w.t, err)
	return snapshot
}

func (w *world) record(sessionID, itemID string, changes ...string) string {
	w.t.Helper()
	w.session(sessionID, itemID)
	w.ok(sessionID, itemID, "report_event", report(changes...))
	return w.eventOf(sessionID)
}

func (w *world) sent() {
	w.t.Helper()
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', message_id = id, sent_at = $1
WHERE kind = 'CARD' AND status = 'PENDING'`, w.env.Clock.Now())
}

func report(changes ...string) string {
	value, err := record.Decode([]byte(`{"outcome": "EVENT", "what_happened": "Protocol launches.", "class": "MAJOR",
"why_it_matters": "Fees reach the token.", "certainty": "HIGH", "not_confirmed": null, "lead": null, "entities": [],
"token_ids": ["uniswap:UNI"], "known_before": false, "stage": null,
"public_at": {"value": "2026-12-23T23:30:00Z", "precision": "EXACT", "basis": "Company post"},
"sources": [{"url": null, "quote": "Protocol launches today.", "verified": true}]}`))
	if err != nil {
		panic(err)
	}
	fields := value.(record.Record)
	for _, change := range changes {
		extra, err := record.Decode([]byte("{" + change + "}"))
		if err != nil {
			panic(change + ": " + err.Error())
		}
		for key, item := range extra.(record.Record) {
			fields[key] = item
		}
	}
	text, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return string(text)
}

func more(relation string, changes ...string) string {
	return report(append([]string{`"relation": "` + relation + `"`}, changes...)...)
}

func quoted(quote string, verified bool) string {
	return fmt.Sprintf(`"sources": [{"quote": %q, "verified": %t}]`, quote, verified)
}
