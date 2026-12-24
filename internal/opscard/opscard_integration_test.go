//go:build integration

package opscard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var tables = []string{
	"events", "agent_sessions", "agent_messages", "items", "event_items", "token_analyses", "cards", "telegram_messages",
}

type world struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	admin *pgx.Conn
	cards *Cards
}

func newWorld(t *testing.T) *world {
	s := testkit.Postgres(t)
	return &world{
		t: t, ctx: testkit.Context(t), store: s, admin: testkit.Admin(t, s),
		cards: newCards(t, func(s *config.Settings) { s.OpsProgressEnabled, s.OpsProgressDelay = true, 15*time.Second }),
	}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) add(table string, row record.Record) {
	w.t.Helper()
	names := make([]string, 0, len(row))
	for name := range row {
		names = append(names, pgx.Identifier{name}.Sanitize())
	}
	content, err := json.Marshal(row)
	if err != nil {
		w.t.Fatal(err)
	}
	list := strings.Join(names, ", ")
	w.exec("INSERT INTO tank."+table+" ("+list+") SELECT "+list+
		" FROM jsonb_populate_record(NULL::tank."+table+", $1::jsonb)", string(content))
}

func (w *world) load(rows record.Record) {
	w.t.Helper()
	w.exec("TRUNCATE tank." + strings.Join(tables, ", tank.") + " RESTART IDENTITY CASCADE")
	for _, table := range tables {
		for _, row := range record.List(rows, table) {
			w.add(table, row.(record.Record))
		}
	}
}

func (w *world) scene(name string) {
	w.t.Helper()
	w.load(sceneRows(w.t, name))
}

func sceneRows(t *testing.T, name string) record.Record {
	t.Helper()
	for _, c := range golden.Load(t, vectors("cards")) {
		if c.Name == name {
			args, err := golden.Args(c)
			if err != nil {
				t.Fatal(err)
			}
			return args[1].(record.Record)
		}
	}
	t.Fatalf("no scene %s", name)
	return nil
}

func (w *world) in(work func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	if err := w.store.InTx(w.ctx, work); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) text(sql string, args ...any) string {
	w.t.Helper()
	var text *string
	if err := w.admin.QueryRow(w.ctx, sql, args...).Scan(&text); err != nil {
		w.t.Fatal(err)
	}
	return value(text)
}

func (w *world) want(expected, sql string, args ...any) {
	w.t.Helper()
	if got := w.text(sql, args...); got != expected {
		w.t.Errorf("got %q, want %q", got, expected)
	}
}

func (w *world) code() string {
	w.t.Helper()
	facts, err := Load(w.ctx, w.store, policy{}, "I")
	if err != nil {
		w.t.Fatal(err)
	}
	return Render(facts, w.cards.limits, testkit.Now()).Code
}

func (w *world) html() string {
	w.t.Helper()
	html, err := w.cards.Render(w.ctx, w.store, "I", testkit.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	return html
}

const cardState = `SELECT concat_ws(' ', status, wanted_rev, sent_rev, attempts, chat_id, dedup_key,
	extract(epoch FROM next_attempt_at - '2026-12-24T00:00:00Z'::timestamptz)::int)
	FROM tank.telegram_messages WHERE kind = 'ITEM' AND item_id = $1`

func TestParity_snapshot(t *testing.T) {
	w, facts := newWorld(t), storedFacts(t)
	golden.Run(t, vectors("cards"), map[string]func(golden.Case) (any, error){
		"ops_card": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			w.load(args[1].(record.Record))
			loaded, err := Load(w.ctx, w.store, policy{}, "I")
			if err != nil {
				return nil, err
			}
			got, _ := json.Marshal(loaded)
			want, _ := json.Marshal(facts[c.Name])
			if string(got) != string(want) {
				t.Errorf("%s: facts.json holds\n%s\nthe database gives\n%s", c.Name, want, got)
			}
			view := w.cards.view(loaded).(record.Record)
			if html := w.html(); html != view["html"] {
				t.Errorf("%s: Render gives\n%s", c.Name, html)
			}
			return view, nil
		},
	}, golden.CompareOptions{})
}

func TestBurstOfChangesKeepsOneRowAndItsFirstTime(t *testing.T) {
	w := newWorld(t)
	w.scene("received_direct")
	for range 4 {
		w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, "I", "I", "missing") })
	}
	w.want("1", `SELECT count(*)::text FROM tank.telegram_messages`)
	w.want("PENDING 4 0 0 -100123 item:I 15", cardState, "I")
}

func TestSessionAndEventTouchTheirItems(t *testing.T) {
	w := newWorld(t)
	w.scene("event_recorded")
	w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Session(ctx, tx, "S") })
	w.want("PENDING 1 0 0 -100123 item:I 15", cardState, "I")
	w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Event(ctx, tx, "E") })
	w.want("PENDING 2 0 0 -100123 item:I 15", cardState, "I")
	w.in(func(ctx context.Context, tx store.Tx) error {
		return errors.Join(w.cards.Session(ctx, tx, "none"), w.cards.Event(ctx, tx, "none"), w.cards.Items(ctx, tx))
	})
	w.want("PENDING 2 0 0 -100123 item:I 15", cardState, "I")
}

func TestProgressOfTheEventClearsAnOvertakenFailure(t *testing.T) {
	w := newWorld(t)
	for _, name := range []string{"turn_failed_after_event", "assessment_exhausted"} {
		w.scene(name)
		w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, "I") })
		if code := w.code(); code != codeFailed {
			t.Errorf("%s: %s", name, code)
		}
		w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Event(ctx, tx, "E") })
		if code := w.code(); code != codeIncomplete {
			t.Errorf("%s after progress: %s", name, code)
		}
	}
}

func TestQuietItemsHaveNoCard(t *testing.T) {
	w := newWorld(t)
	for _, status := range []string{"BASELINE", "EVIDENCE", "DUPLICATE"} {
		w.scene("received_direct")
		w.add("items", record.Record{
			"item_id": "J", "source_id": "S16", "external_id": "y", "status": "NEW", "observed_at": "2026-12-20T10:00:00Z",
		})
		w.exec(`UPDATE tank.items SET status = $1, duplicate_of = CASE WHEN $1 = 'DUPLICATE' THEN 'J' END
			WHERE item_id = 'I'`, status)
		w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, "I") })
		w.want("0", `SELECT count(*)::text FROM tank.telegram_messages`)
	}
}

func TestFailedCardComesBackWithTheNextChange(t *testing.T) {
	w := newWorld(t)
	w.scene("received_direct")
	w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, "I") })
	w.exec(`UPDATE tank.telegram_messages SET status = 'FAILED', attempts = 1, error = 'HTTP 400'`)
	w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Items(ctx, tx, "I") })
	w.want("PENDING 0", `SELECT status || ' ' || attempts FROM tank.telegram_messages`)
}

func TestRolledBackChangeLeavesTheCard(t *testing.T) {
	w := newWorld(t)
	w.scene("event_recorded")
	w.in(func(ctx context.Context, tx store.Tx) error { return w.cards.Event(ctx, tx, "E") })
	failed := errors.New("failed")
	err := w.store.InTx(w.ctx, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(w.cards.Event(ctx, tx, "E"), failed)
	})
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	w.want("PENDING 1 0 0 -100123 item:I 15", cardState, "I")
}

func TestOverlappingChangesDoNotDeadlock(t *testing.T) {
	w := newWorld(t)
	w.scene("received_direct")
	w.add("items", record.Record{
		"item_id": "J", "source_id": "S16", "external_id": "y", "status": "NEW", "observed_at": "2026-12-20T10:00:00Z",
	})
	const rounds = 25
	done := make(chan error)
	for _, order := range [][]string{{"I", "J"}, {"J", "I"}} {
		go func() {
			var err error
			for range rounds {
				err = errors.Join(err, w.store.InTx(w.ctx, func(ctx context.Context, tx store.Tx) error {
					return w.cards.Items(ctx, tx, order...)
				}))
			}
			done <- err
		}()
	}
	if err := errors.Join(<-done, <-done); err != nil {
		t.Fatal(err)
	}
	w.want("50 50", `SELECT string_agg(wanted_rev::text, ' ') FROM tank.telegram_messages`)
}

func TestMergedEventIsFollowedToItsSurvivor(t *testing.T) {
	w := newWorld(t)
	w.scene("later_item_waiting")
	before := w.html()
	for _, name := range []string{"OLD", "OLDER"} {
		into := map[string]string{"OLD": "E", "OLDER": "OLD"}[name]
		w.add("events", record.Record{
			"event_id": name, "statement": "Old statement", "token_ids": []any{}, "entities": []any{},
			"lifecycle": "MERGED", "merged_into": into, "stage": "RUMOR", "stage_verified": false, "certainty": "HIGH",
			"known_at": "2026-12-20T10:00:00Z", "last_news_at": "2026-12-20T10:00:00Z", "reviews": []any{},
		})
	}
	w.exec(`UPDATE tank.agent_sessions SET event_id = 'OLDER'`)
	if after := w.html(); after != before {
		t.Errorf("got\n%s\nwant\n%s", after, before)
	}
}

func TestFailedMarketAnalysisStaysAStepToWaitFor(t *testing.T) {
	w := newWorld(t)
	w.scene("needs_market")
	before := w.html()
	w.add("agent_messages", record.Record{
		"session_id": "S", "seq": 70, "kind": "TOOL_RESULT", "tool": "get_market_truth", "tool_status": "ERROR",
		"call_id": "c70", "content": record.Record{"text": "TimeoutError"}, "created_at": "2026-12-20T10:30:00Z",
	})
	if after := w.html(); after != before || w.code() != codeAnalyzing {
		t.Errorf("got\n%s\nwant\n%s", after, before)
	}
}

func TestInvalidPublicationCallsAreNotRefusals(t *testing.T) {
	w := newWorld(t)
	w.scene("update_refused")
	for seq, message := range map[int]record.Record{
		80: {"tool_status": "ERROR", "content": record.Record{"text": `{"published":false,"reason":"STALE"}`}},
		81: {"tool_status": "REFUSED", "content": record.Record{"text": "not a document"}},
		82: {"tool_status": "REFUSED", "content": record.Record{"text": `{"error":"wrong arguments"}`}},
	} {
		message["session_id"], message["seq"], message["kind"] = "S", seq, "TOOL_RESULT"
		message["tool"], message["call_id"] = "publish_card", fmt.Sprint("c", seq)
		message["created_at"] = "2026-12-20T11:00:00Z"
		w.add("agent_messages", message)
	}
	if html := w.html(); !strings.Contains(html, reasons["NO_MATERIAL_CHANGE"]) {
		t.Errorf("got\n%s", html)
	}
	w.add("agent_messages", record.Record{
		"session_id": "S", "seq": 90, "kind": "TOOL_RESULT", "tool": "publish_card", "tool_status": "OK", "call_id": "c90",
		"content": record.Record{"text": `{"published":true,"version":2}`}, "created_at": "2026-12-20T11:01:00Z",
	})
	if code := w.code(); code != codeSent {
		t.Errorf("after an accepted card: %s", code)
	}
}

func TestMessagesWithZeroBytesAreRead(t *testing.T) {
	w := newWorld(t)
	w.scene("reminded_result")
	w.exec(`UPDATE tank.agent_messages SET content = '{"payload":{"item_id":"I","reminder":3},"text":"a\u0000b"}'`)
	if html := w.html(); !strings.Contains(html, "напоминание 3/20") {
		t.Errorf("got\n%s", html)
	}
	w.scene("update_refused")
	w.exec(`UPDATE tank.agent_messages SET content = '{"text":"{\"published\":false,\"reason\":\"STALE\",\"x\":\"\\u0000\"}"}'
		WHERE kind = 'TOOL_RESULT'`)
	if html := w.html(); !strings.Contains(html, reasons["STALE"]) {
		t.Errorf("got\n%s", html)
	}
}

func TestPageThatCouldNotBeLoaded(t *testing.T) {
	w := newWorld(t)
	w.scene("filter_failed")
	w.exec(`UPDATE tank.items SET content_hash = NULL, outcome = 'HTTPStatusError'`)
	if html := w.html(); !strings.Contains(html, "Этап загрузка страницы; HTTPStatusError") {
		t.Errorf("got\n%s", html)
	}
}

func TestFilterLineFollowsTheSourceAndNotTheRouting(t *testing.T) {
	w := newWorld(t)
	w.scene("unfiltered_item_compared_with_events")
	const passed, skipped = "пройден · релевантность 100%, порог 50%", "пропущен"
	for _, c := range []struct{ source, meta, line string }{
		{"S16", `{}`, skipped},
		{"S25", `{"subtype": "releases"}`, skipped},
		{"S25", `{"subtype": "commits"}`, passed},
		{"S29", `{"author_role": "ORGANIZATION"}`, skipped},
		{"S29", `{"author_role": "OTHER"}`, passed},
		{"S30", `{}`, passed},
	} {
		w.exec(`UPDATE tank.items SET source_id = $1, meta = $2::jsonb`, c.source, c.meta)
		if html := w.html(); !strings.Contains(html, "<b>Фильтр:</b> "+c.line+"\n") {
			t.Errorf("%s %s: got\n%s", c.source, c.meta, html)
		}
	}
}

func TestCardOfAMissingItem(t *testing.T) {
	w := newWorld(t)
	_, err := w.cards.Render(w.ctx, w.store, "nothing", testkit.Now())
	if err == nil || err.Error() != "Item nothing does not exist" {
		t.Errorf("got %v", err)
	}
}
