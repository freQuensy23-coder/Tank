//go:build integration

package sessionimport

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/cutover"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestImportOnceAndVerify(t *testing.T) {
	w := converted(t)
	w.exportAll()
	w.convert()
	ctx := testkit.Context(t)
	before := w.text(journalSQL)

	dry, err := w.run(false)
	must(t, err)
	same(t, "a dry run changed the journal", w.text(journalSQL) == before, true)
	same(t, "applied", dry.Applied, false)

	report, err := w.run(true)
	must(t, err)
	same(t, "the dry run foretold", dry.Imported, report.Imported)
	same(t, "imported", report.Imported, []Imported{
		{SessionID: other, Messages: 3, Inputs: 1, Responses: 1},
		{SessionID: good, Messages: 9, Inputs: 2, Responses: 3, Results: 3},
	})
	same(t, "resumed", report.Resumed, []string{"ITM-SEED-unfinished"})
	expect(t, "left", report.Left, map[string]string{
		"sesn_seed_ended": "the session is closed", "sesn_foreign": "not in the new database",
	})
	empty := map[string]string{
		bad: "is damaged", dream: "the type agent.dream cannot be imported", "sesn_seed_unnamed": "OpenMA answered 500",
		gone: "archived", "SYNTHETIC-SESSION-01MAJSYRZDVPN2S5HCYS94FPDS": "does not hold this session",
	}
	expect(t, "empty", report.Empty, empty)
	same(t, "sessions with a journal", w.text(`SELECT string_agg(DISTINCT session_id, ' ' ORDER BY session_id) FROM tank.agent_messages WHERE seq IS NOT NULL`), other+" "+good)
	same(t, "keys", w.text(`SELECT string_agg(dedup_key, ' ' ORDER BY seq) FROM tank.agent_messages WHERE session_id = $1 AND kind = 'INPUT' AND seq IS NOT NULL`, good),
		"item:ITM-SEED-unassessed item:ITM-SEED-unfinished")
	same(t, "refusal", w.text(`SELECT tool || ' ' || (content ->> 'reason') FROM tank.agent_messages WHERE session_id = $1 AND tool_status = 'REFUSED'`, good), "get_event not now")

	after := w.text(journalSQL)
	again, err := w.run(true)
	must(t, err)
	same(t, "a second import changed the journal", w.text(journalSQL) == after, true)
	same(t, "again", []any{again.Imported, again.Before, again.Resumed}, []any{[]Imported{}, []string{other, good}, []string{}})
	expect(t, "empty again", again.Empty, empty)

	if result, err := w.cut.Verify(ctx); err != nil {
		t.Errorf("%v %+v", err, result.Faults)
	}
}

func TestAnInterruptedImportGoesOn(t *testing.T) {
	w := converted(t)
	w.exportAll()
	w.convert()
	w.exec(`CREATE FUNCTION public.broken() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'broken'; END $$`)
	w.exec(`CREATE TRIGGER broken BEFORE INSERT ON tank.agent_messages FOR EACH ROW WHEN (NEW.session_id = '` + good + `' AND NEW.kind = 'SUMMARY') EXECUTE FUNCTION public.broken()`)
	if _, err := w.run(true); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("%v", err)
	}
	same(t, "no half of a conversation", w.text(`SELECT string_agg(DISTINCT session_id, ' ') FROM tank.agent_messages WHERE seq IS NOT NULL`), other)
	w.exec(`DROP TRIGGER broken ON tank.agent_messages`)
	report, err := w.run(true)
	must(t, err)
	same(t, "the rest", []any{report.Before, len(report.Imported), report.Resumed}, []any{[]string{other}, 1, []string{"ITM-SEED-unfinished"}})
}

func TestMessagesThatStillWaitAreNotDoubled(t *testing.T) {
	w := converted(t)
	w.convert()
	var session, key string
	must(t, w.admin.QueryRow(testkit.Context(t), `SELECT m.session_id, m.dedup_key FROM tank.agent_messages m JOIN ops.agent_sessions o USING (session_id)
WHERE m.dedup_key LIKE 'telegram:%' AND o.status = 'OPEN' ORDER BY m.id LIMIT 1`).Scan(&session, &key))
	chat := w.text(`SELECT chat_id || ' ' || message_id FROM tank.telegram_messages WHERE 'telegram:' || id = $1`, key)
	question := w.text(`SELECT document ->> 'question_id' FROM out.user_questions WHERE document ->> 'session_id' = $1
AND coalesce(document ->> 'answer_status', '') = '' AND (document ->> 'chat_id') || ' ' || (document ->> 'reply_to_message_id') = $2`, session, chat)
	w.exec(`DELETE FROM ops.tool_calls`)
	w.log(session, `[{"message_id": "m1", "remote_event_id": "a", "payload": {"kind": "OTHER"}},
{"message_id": "m2", "remote_event_id": "b", "payload": {"kind": "USER_QUESTION", "question_id": "`+question+`"}}]`)
	w.save(session, wire(says("a", "user.message", "first"), runs("1", "a"), says("2", "agent.message", "answer"), says("b", "user.message", "the question")))
	report, err := w.run(true)
	must(t, err)
	same(t, "imported", len(report.Imported), 1)
	same(t, "question", w.text(`SELECT string_agg(coalesce(seq::text, 'waiting'), ' ') FROM tank.agent_messages WHERE session_id = $1 AND dedup_key = $2`, session, key), "waiting")
	same(t, "inputs", w.text(`SELECT string_agg(dedup_key, ' ') FROM tank.agent_messages WHERE session_id = $1 AND kind = 'INPUT' AND seq IS NOT NULL`, session), "openma:a")
}

func TestWhenConversationsAreNotImported(t *testing.T) {
	w := converted(t)
	refusal := func(part string) {
		t.Helper()
		if _, err := w.run(true); err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("got %v, want %q", err, part)
		}
	}
	refusal("the export is not finished")
	w.list(manifest{Version: 9})
	refusal("is not a list of exported sessions")
	w.exportAll()
	refusal("run tank cutover pg first")
	w.convert()
	lock, held, err := w.store.AcquireSessionLock(testkit.Context(t), serveLock)
	if err != nil || !held {
		t.Fatal(held, err)
	}
	refusal("Another tank process holds the lock")
	must(t, lock.Release(testkit.Context(t)))
	must(t, cutover.Release(w.data, olddb.Now()))
	refusal("conversations can only be imported before that")
	count, _, err := store.One[int](testkit.Context(t), w.store, `SELECT count(*) FROM tank.agent_messages WHERE seq IS NOT NULL`, nil)
	must(t, err)
	same(t, "rows", count, 0)
}
