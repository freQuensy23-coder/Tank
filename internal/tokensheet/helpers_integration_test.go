//go:build integration

package tokensheet_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
)

const (
	token     = "uniswap:UNI"
	aave      = "aave:AAVE"
	session   = "SES-1"
	event     = "EVT-00000000000000000000000001"
	other     = "EVT-00000000000000000000000002"
	page      = "https://uniswap.org/fees"
	second    = "https://uniswap.org/vote"
	foreign   = "https://uniswap.org/foreign"
	opsChat   = int64(-200)
	admin     = int64(5)
	oldText   = "## Fees\nOld.\n"
	newText   = "## Fees\nCurrent.\n"
	onlyFound = "https://uniswap.org/found"
	because   = "Verified event changed the protocol fee switch."
)

type outbox struct{ contracts.Outbox }

func (outbox) Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (int64, bool, error) {
	content, err := json.Marshal(m.Content)
	if err != nil {
		return 0, false, err
	}
	return telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: m.Kind, DedupKey: m.Key, ChatID: m.ChatID, EventID: &m.EventID,
		SessionID: &m.SessionID, SheetID: &m.SheetID, Content: content, CreatedAt: testkit.Now(),
	})
}

type world struct {
	t     *testing.T
	store *store.Store
	clock *clock.Fake
	*tokensheet.Service
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func generation(t *testing.T, botToken string) *config.Generation {
	t.Helper()
	real := testkit.Generation(t)
	files := map[string][]byte{}
	for _, name := range real.Files("") {
		content, err := real.Bytes(name)
		must(t, err)
		files[name] = content
	}
	settings := real.Settings()
	settings.TelegramToken = config.Secret(botToken)
	gen, err := config.NewTestGeneration(settings, files, "test", "test")
	must(t, err)
	return gen
}

func service(t *testing.T, s *store.Store, now clock.Clock, botToken string, chat int64) *tokensheet.Service {
	t.Helper()
	made, err := tokensheet.New(tokensheet.Deps{
		Store: s, Gen: generation(t, botToken), Clock: now, Outbox: outbox{}, OpsChat: chat,
	})
	must(t, err)
	return made
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: testkit.Postgres(t), clock: testkit.Clock()}
	w.Service = service(t, w.store, w.clock, "fake", opsChat)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{event, other} {
			if err := eventsdb.Create(ctx, tx, rows.Event{
				EventID: id, Statement: "x", Lifecycle: rows.LifecycleOpen, TokenIDs: []string{token}, KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
			}); err != nil {
				return err
			}
		}
		for id, of := range map[string]string{session: event, "SES-2": other} {
			if err := agentdb.AddSession(ctx, tx, rows.Session{
				SessionID: id, EventID: of, Status: rows.SessionOpen, OpenedAt: testkit.Now(),
				LastInputAt: testkit.Now(), Model: "model", PromptVersion: "prompt",
			}); err != nil {
				return err
			}
		}
		return nil
	}))
	w.page("web-1", session, "FETCHED_PAGE", page, "")
	w.page("web-2", session, "FETCHED_PAGE", second+"/en", second)
	w.page("web-3", session, "SEARCH_RESULT", onlyFound, "")
	w.page("web-4", "SES-2", "FETCHED_PAGE", foreign, "")
	return w
}

func (w *world) page(id, sessionID, kind, url, requested string) {
	w.t.Helper()
	meta := map[string]string{"evidence_kind": kind}
	if requested != "" {
		meta["requested_url"] = requested
	}
	w.execute(`INSERT INTO tank.items (item_id, source_id, external_id, url, observed_at, status, session_id, meta)
VALUES ($1::text, 'WEB', $1::text, $2, $3, 'EVIDENCE', $4, $5)`, id, url, testkit.Now(), sessionID, meta)
}

func (w *world) execute(sql string, args ...any) {
	w.t.Helper()
	_, err := w.store.Exec(testkit.Context(w.t), sql, args...)
	must(w.t, err)
}

func arguments(markdown string) record.Record {
	return record.Record{
		"token_id": token, "updated_markdown": markdown, "reason": because, "evidence_urls": []any{page},
	}
}

func call(trigger contracts.InputKind) contracts.ToolCall {
	return contracts.ToolCall{
		Tool: "propose_token_context_edit", SessionID: session, EventID: event, Trigger: trigger,
	}
}

func (w *world) ask(c contracts.ToolCall, args record.Record) (answer record.Record, err error) {
	err = w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) error {
		answer, err = w.Propose(ctx, tx, c, args)
		return err
	})
	return answer, err
}

func (w *world) imported(tokenID, markdown string) *rows.Sheet {
	w.t.Helper()
	sheet, err := w.Import(testkit.Context(w.t), tokenID, markdown, w.clock.Now())
	must(w.t, err)
	return sheet
}

func (w *world) current(tokenID string) *rows.Sheet {
	w.t.Helper()
	sheet, err := w.Current(testkit.Context(w.t), w.store, tokenID)
	must(w.t, err)
	return sheet
}

func (w *world) sheet(id int64) rows.Sheet {
	w.t.Helper()
	found, ok, err := store.One[rows.Sheet](testkit.Context(w.t), w.store, `SELECT sheet_id, token_id, revision, base_revision,
  status, markdown, reason, event_id, evidence_urls, created_at, decided_at, decided_by
FROM tank.token_sheets WHERE sheet_id = `+record.PyStr(id), nil)
	must(w.t, err)
	if !ok {
		w.t.Fatalf("no sheet %d", id)
	}
	return found
}

func (w *world) count(table string) int64 {
	w.t.Helper()
	n, _, err := store.One[int64](testkit.Context(w.t), w.store, `SELECT count(*) FROM tank.`+table, nil)
	must(w.t, err)
	return n
}

func (w *world) proposed(markdown string, messageID int64) int64 {
	w.t.Helper()
	_, err := w.ask(call(contracts.NewItem), arguments(markdown))
	must(w.t, err)
	id, _, err := store.One[int64](testkit.Context(w.t), w.store, `SELECT max(sheet_id) FROM tank.token_sheets`, nil)
	must(w.t, err)
	if messageID == 0 {
		return id
	}
	must(w.t, w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) error {
		message, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeySheet(id))
		if err != nil {
			return err
		}
		_, _, err = telegramdb.SetSent(ctx, tx, message.ID, messageID, 1, testkit.Now())
		return err
	}))
	return id
}

func (w *world) decided(id, chatID, messageID int64) (string, bool) {
	w.t.Helper()
	text, applied, err := w.Decide(testkit.Context(w.t), id, chatID, messageID, admin)
	must(w.t, err)
	return text, applied
}

func (w *world) waiting(n int64) func() bool {
	return func() bool {
		blocked, _, err := store.One[int64](testkit.Context(w.t), w.store, `SELECT count(*) FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock'`, nil)
		return err == nil && blocked >= n
	}
}

func seeded(t *testing.T, symbol string) string {
	t.Helper()
	for _, c := range golden.Load(t, "testdata/golden/documents.jsonl.gz") {
		if c.Name == symbol {
			var text string
			must(t, json.Unmarshal(c.Out, &text))
			return text
		}
	}
	t.Fatalf("no document %s", symbol)
	return ""
}
