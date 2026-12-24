//go:build integration

package sessionimport

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	good  = "sesn_seed_newer"
	bad   = "sesn_seed_older"
	other = "sesn_seed_failed"
	dream = "autonomous-session"
	gone  = "NATIVE-SESSION-01MAJSZHFK9SNC543W2785X2MV"

	addCallSQL = `INSERT INTO ops.tool_calls (storage_key, call_id, session_id, tool, status, requested_at, requested_at_prec, document)
VALUES (@session || ':' || @call, @call, @session, @tool, @status, now(), 'COLLECTION_ONLY', @document::jsonb)`

	journalSQL = `SELECT coalesce(string_agg(concat_ws('|', session_id, seq, kind, dedup_key, call_id, tool, tool_status, content::text,
  replaces_to, created_at), E'\n' ORDER BY session_id, seq NULLS LAST, id), '') FROM tank.agent_messages`
)

type world struct {
	t     *testing.T
	store *store.Store
	admin *pgx.Conn
	dir   string
	data  string
	files []exported
	cut   *cutover.Cutover
}

func converted(t *testing.T) *world {
	t.Helper()
	s, admin := olddb.Open(t)
	w := &world{t: t, store: s, admin: admin, dir: t.TempDir(), data: t.TempDir()}
	w.log(good, `[
 {"message_id": "m1", "remote_event_id": "in-1", "turn_status": "DONE", "payload": {"kind": "NEW_ITEM", "item_id": "ITM-SEED-unassessed"}},
 {"message_id": "m2", "remote_event_id": "in-2", "turn_status": "DONE", "payload": {"kind": "NEW_ITEM", "item_id": "ITM-SEED-unfinished"}}]`)
	w.log(other, `[{"message_id": "m1", "remote_event_id": "f-1", "turn_status": "FAILED", "payload": {"kind": "NEW_ITEM", "item_id": "ITM-SEED-sessionfailed"}}]`)
	w.exec(addCallSQL, pgx.NamedArgs{
		"session": good, "call": callB, "tool": "get_event", "status": "REFUSED",
		"document": `{"input": {}, "result": {"ok": false, "error": {"type": "ValueError", "reason": "not now", "category": "VALIDATION"}}, "native_result_body": null}`,
	})
	fake := clock.NewFake(olddb.Now())
	cut, err := cutover.New(cutover.Deps{
		DatabaseURL: w.url(), DataDir: w.data, Sources: olddb.Sources(t), Chats: chats(), Build: "test", Clock: fake,
	})
	must(t, err)
	w.cut = cut
	return w
}

func (w *world) convert() {
	w.t.Helper()
	url := w.store.Pool().Config().ConnConfig.ConnString()
	w.store.Close()
	_, err := w.cut.PG(testkit.Context(w.t))
	must(w.t, err)
	w.store, err = store.Open(testkit.Context(w.t), store.Config{URL: url, MinConn: 1, MaxConn: 4, Clock: clock.NewFake(olddb.Now())})
	must(w.t, err)
	w.t.Cleanup(w.store.Close)
}

func chats() pg.Chats {
	return pg.Chats{Alerts: olddb.Alerts, Ops: olddb.Ops, Names: olddb.Names()}
}

func (w *world) url() string { return w.store.Pool().Config().ConnConfig.ConnString() }

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	olddb.Exec(w.t, w.admin, sql, args...)
}

func (w *world) log(session, entries string) {
	w.t.Helper()
	w.exec(`UPDATE ops.agent_sessions SET document = jsonb_set(document, '{message_log}', $2::jsonb) WHERE session_id = $1`, session, entries)
}

func (w *world) save(session string, found []json.RawMessage) {
	w.t.Helper()
	raw, err := json.Marshal(map[string]any{"session": map[string]string{"id": session}, "events": found})
	must(w.t, err)
	name := session + ".json"
	must(w.t, os.WriteFile(filepath.Join(w.dir, name), raw, 0o600))
	w.files = append(w.files, exported{SessionID: session, File: name, Events: len(found), SHA256: record.SHA256Bytes(raw)})
	w.list(manifest{
		Version: manifestVersion, Sessions: w.files, Left: []Finding{{gone, "archived"}},
		Failed: []Finding{{"sesn_seed_unnamed", "OpenMA answered 500"}},
	})
}

func (w *world) list(m manifest) {
	w.t.Helper()
	raw, err := json.Marshal(m)
	must(w.t, err)
	must(w.t, os.WriteFile(filepath.Join(w.dir, manifestFile), raw, 0o600))
}

func (w *world) exportAll() {
	w.t.Helper()
	_, conversation := recorded(w.t)
	w.save(good, conversation)
	w.save(other, wire(says("f-1", "user.message", "look"), runs("f-2", "f-1"), says("f-3", "agent.message", "looked")))
	w.save(dream, wire(`{"id":"x","type":"agent.dream"}`))
	w.save("sesn_seed_ended", wire(says("e", "agent.message", "bye")))
	w.save("sesn_foreign", wire(says("e", "agent.message", "bye")))
	w.save(bad, conversation)
	must(w.t, os.WriteFile(filepath.Join(w.dir, bad+".json"), []byte("{}"), 0o600))
}

func wire(found ...string) []json.RawMessage {
	raw := make([]json.RawMessage, len(found))
	for i, line := range found {
		raw[i] = json.RawMessage(line)
	}
	return raw
}

func (w *world) importer(now time.Time) *Importer {
	w.t.Helper()
	settings, err := testkit.Generation(w.t).Agent()
	must(w.t, err)
	i, err := New(Deps{
		DatabaseURL: w.url(), DataDir: w.data, Sources: olddb.Sources(w.t), Chats: chats(), Secrets: redact.NewSet(secret),
		CompactionTokens: settings.CompactionTokens, Build: "test", Clock: clock.NewFake(now),
	})
	must(w.t, err)
	return i
}

func (w *world) run(apply bool) (Report, error) {
	w.t.Helper()
	return w.importer(olddb.Now()).Run(testkit.Context(w.t), w.dir, apply)
}

func (w *world) text(sql string, args ...any) string {
	w.t.Helper()
	var value string
	must(w.t, w.admin.QueryRow(testkit.Context(w.t), sql, args...).Scan(&value))
	return value
}

func reasons(found []Finding) map[string]string {
	named := map[string]string{}
	for _, f := range found {
		named[f.SessionID] = f.Reason
	}
	return named
}

func expect(t *testing.T, what string, got []Finding, want map[string]string) {
	t.Helper()
	named := reasons(got)
	same(t, what, slices.Sorted(maps.Keys(named)), slices.Sorted(maps.Keys(want)))
	for id, part := range want {
		if !strings.Contains(named[id], part) {
			t.Errorf("%s %s: %q, want %q", what, id, named[id], part)
		}
	}
}
