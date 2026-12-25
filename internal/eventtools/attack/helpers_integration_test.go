//go:build integration

package attack_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/card"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/read"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/web"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/write"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/inbox"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	opsChat = int64(-200)
	bound   = scenario.Event
	foreign = scenario.Survivor
	token   = scenario.Token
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

type market struct{}

func (market) Escalate(context.Context, string, []contracts.TokenPriority, contracts.Anchor, time.Time) error {
	return nil
}

func (market) Rows(context.Context, string, clickhouse.Params) ([]record.Record, error) {
	return nil, nil
}

type truths struct{ w *world }

func (f truths) Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	view := f.w.base.Truths()
	view["cutoff"], view["token_id"] = cutoff.Format(time.RFC3339), tokenID
	view["cutoff_prec"] = "BUCKET(1m)"
	made := rows.Analysis{
		AnalysisID: f.w.ids.NewID(rows.PrefixAnalysis), EventID: eventID, TokenID: tokenID, Cutoff: cutoff,
		CreatedAt: f.w.base.Clock.Now(), Truth: view, Build: "build",
	}
	return &made, f.w.base.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddAnalysis(ctx, tx, made)
	})
}

type prompts struct{ contracts.Prompts }

func (prompts) Build(context.Context) (contracts.PromptBundle, error) {
	return contracts.PromptBundle{System: "system", Version: "prompt"}, nil
}

type everySource struct{}

func (everySource) IsFiltered(string, string, string) bool { return false }

type internet struct{}

func (internet) Search(
	context.Context, string, func(context.Context, contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	return nil, nil
}

func (internet) Fetch(_ context.Context, url string, _ time.Duration) (contracts.Page, error) {
	return contracts.Page{
		URL: url, FinalURL: url, Status: 200, ContentType: "text/html", Body: []byte("<p>Page</p>"), Text: "Page",
		Title: "Page", FetchedAt: testkit.Now(),
	}, nil
}

type world struct {
	t     *testing.T
	base  *scenario.World
	ids   clock.IDGen
	gen   *config.Generation
	tools *eventtools.Dispatcher
	cards *opscard.Cards
	box   *outbox.Outbox
	work  *session.Service

	mu    sync.Mutex
	calls int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, base: scenario.Begin(t)}
	w.ids = clock.SystemIDs{Clock: clock.System{}}
	settings := w.base.Gen.Settings()
	settings.OpsProgressEnabled, settings.TokenContextEnabled, settings.TelegramToken = true, true, "fake"
	var err error
	w.gen, err = config.Resolve(settings)
	must(t, err)
	names, err := identity.New(identity.Deps{Gen: w.gen})
	must(t, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: w.gen, Identity: names})
	must(t, err)
	now, quiet := w.base.Clock, slog.New(slog.DiscardHandler)
	w.cards, err = opscard.New(opscard.Deps{Gen: w.gen, Clock: now, Policy: everySource{}, OpsChat: opsChat})
	must(t, err)
	box, err := outbox.New(outbox.Deps{Store: w.base.Store, Clock: now})
	must(t, err)
	w.box = box
	sheets, err := tokensheet.New(tokensheet.Deps{Store: w.base.Store, Gen: w.gen, Clock: now, Outbox: box, OpsChat: opsChat})
	must(t, err)
	answers, err := inbox.New(inbox.Deps{
		Store: w.base.Store, Gen: w.gen, Clock: now, Outbox: box, AlertsChat: scenario.AlertsChat, OpsChat: opsChat,
	})
	must(t, err)
	sessions, err := session.New(session.Deps{
		Store: w.base.Store, Gen: w.gen, Clock: now, IDs: w.ids, OpsCards: w.cards, Prompts: prompts{}, TokenSheets: sheets,
		Answers: answers,
	})
	must(t, err)
	w.work = sessions
	engine, err := decision.New(decision.Deps{Generation: w.gen, IDs: w.ids})
	must(t, err)
	reads, err := read.New(read.Deps{Gen: w.gen, Clock: now, Identity: names, Market: market{}})
	must(t, err)
	pages, err := web.New(web.Deps{Gen: w.gen, Clock: now, Searcher: internet{}, PageFetcher: internet{}, Log: quiet})
	must(t, err)
	writes, err := write.New(write.Deps{
		Gen: w.gen, Identity: names, Sessions: sessions, OpsCards: w.cards, Clock: now, IDs: w.ids,
	})
	must(t, err)
	computed, err := compute.New(compute.Deps{
		Store: w.base.Store, Gen: w.gen, Clock: now, IDs: w.ids, Market: market{}, Truth: truths{w}, Engine: engine,
		OpsCards: w.cards, Folders: sessions, Projection: contract,
	})
	must(t, err)
	published, err := publish.New(publish.Deps{
		Gen: w.gen, Clock: now, Cards: card.New(), Outbox: box, OpsCards: w.cards, AlertsChat: scenario.AlertsChat, Log: quiet,
	})
	must(t, err)
	planned, err := plan.New(plan.Deps{Gen: w.gen, Clock: now, IDs: w.ids, TokenSheets: sheets})
	must(t, err)
	for _, id := range []string{"SES-1", "SES-2", "SES-3"} {
		must(t, os.MkdirAll(filepath.Join(sessions.Folder(id), "workspace"), 0o755))
	}
	w.tools, err = eventtools.New(eventtools.Deps{
		Store: w.base.Store, Contract: contract, Secrets: redact.NewSet(), Log: quiet,
		Sets: []contracts.ToolSet{reads, pages, writes, computed, published, planned, sessions},
	})
	must(t, err)
	_, err = sheets.Import(w.ctx(), token, sheetText, now.Now())
	must(t, err)
	return w
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.base.Store.Exec(w.ctx(), sql, args...)
	must(w.t, err)
}

func (w *world) list(sql string, args ...any) string {
	w.t.Helper()
	found, err := w.base.Admin.Query(w.ctx(), sql, args...)
	must(w.t, err)
	lines, err := pgx.CollectRows(found, pgx.RowTo[string])
	must(w.t, err)
	return strings.Join(lines, " | ")
}

func (w *world) delivered(sessionID string) {
	w.t.Helper()
	for _, sql := range []string{
		`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
SELECT event_id, 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', false, 'b', $2 FROM tank.agent_sessions WHERE session_id = $1`,
		`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status,
  created_at, sent_at)
SELECT 'OUT', 'CARD', 'card:' || event_id || ':1', -1001, 100, event_id, 1, 'SENT', $2, $2
FROM tank.agent_sessions WHERE session_id = $1`,
	} {
		_, err := w.base.Admin.Exec(w.ctx(), sql, sessionID, w.base.Clock.Now())
		must(w.t, err)
	}
}

func (w *world) event(n int, tokens ...string) string {
	w.t.Helper()
	id := fmt.Sprintf("EVT-%026d", n)
	w.base.InTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Insert(ctx, tx, rows.Event{
			EventID: id, Statement: "Event " + id, Lifecycle: rows.LifecycleOpen, Stage: "RUMOR", Certainty: "LOW",
			TokenIDs: tokens, KnownAt: w.base.Clock.Now(), LastNewsAt: w.base.Clock.Now(),
		})
	})
	return id
}

func (w *world) session(id, eventID string) string {
	w.t.Helper()
	w.base.InTx(func(ctx context.Context, tx store.Tx) error {
		var event *string
		if eventID != "" {
			event = &eventID
		}
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: id, EventID: event, Status: rows.SessionOpen, OpenedAt: w.base.Clock.Now(),
			LastInputAt: w.base.Clock.Now(), Model: "model", PromptVersion: "prompt",
		})
	})
	return id
}

func (w *world) item(n int, sessionID string) string {
	w.t.Helper()
	id := fmt.Sprintf("ITM-%026d", n)
	w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, title, observed_at, status, session_id)
VALUES ($1::text, 'S01', $1::text, 'Title', $2, 'WITH_AGENT', $3)`, id, w.base.Clock.Now(), sessionID)
	w.base.InTx(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, id) })
	return id
}

func (w *world) call(sessionID, tool, raw string, more ...string) contracts.ToolCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	call := contracts.ToolCall{
		Tool: tool, SessionID: sessionID, CallID: fmt.Sprint("call-", w.calls), CalledAt: w.base.Clock.Now(),
		Raw: json.RawMessage(raw),
	}
	if len(more) > 0 {
		call.ItemID = more[0]
	}
	if len(more) > 1 {
		call.Trigger = contracts.InputKind(more[1])
	}
	return call
}

func (w *world) dispatch(call contracts.ToolCall) contracts.ToolResult {
	w.t.Helper()
	result, err := w.tools.Dispatch(w.ctx(), call, scenario.Write(call))
	if err != nil {
		w.t.Errorf("%s %s: %v", call.Tool, call.CallID, err)
	}
	return result
}

func (w *world) together(calls ...contracts.ToolCall) []contracts.ToolResult {
	w.t.Helper()
	results, start := make([]contracts.ToolResult, len(calls)), make(chan struct{})
	ctx := w.ctx()
	var running sync.WaitGroup
	for i, call := range calls {
		running.Go(func() {
			<-start
			result, err := w.tools.Dispatch(ctx, call, scenario.Write(call))
			if err != nil {
				w.t.Errorf("%s %s: %v", call.Tool, call.CallID, err)
			}
			results[i] = result
		})
	}
	close(start)
	running.Wait()
	return results
}

func (w *world) state() string {
	w.t.Helper()
	var parts []string
	for _, table := range []string{
		"events", "event_items", "watches", "calls", "cards", "token_analyses", "items", "agent_messages", "agent_sessions",
		"token_sheets", "telegram_messages", "capture_targets",
	} {
		parts = append(parts, table+": "+w.list(`SELECT x FROM (SELECT to_jsonb(r)::text AS x FROM tank.`+table+` r) y ORDER BY x`))
	}
	return strings.Join(parts, "\n")
}

func (w *world) fire(watchID string) (changed bool) {
	err := w.base.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, bound); err != nil {
			return err
		}
		watch, err := eventsdb.Fire(ctx, tx, watchID, w.base.Clock.Now())
		changed = watch != nil
		return err
	})
	if err != nil {
		w.t.Error(err)
	}
	return changed
}
