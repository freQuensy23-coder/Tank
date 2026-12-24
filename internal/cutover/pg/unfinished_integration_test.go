//go:build integration

package pg

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
)

func patch(t *testing.T, admin *pgx.Conn, sql string, args ...any) {
	t.Helper()
	olddb.Exec(t, admin, `SET session_replication_role = replica`)
	olddb.Exec(t, admin, sql, args...)
	olddb.Exec(t, admin, `RESET session_replication_role`)
}

func same(t *testing.T, admin *pgx.Conn, sql, want string) {
	t.Helper()
	if got := strings.Join(texts(t, admin, sql), "|"); got != want {
		t.Errorf("%s\n got %s\nwant %s", sql, got, want)
	}
}

func TestItemsTheOldServiceGaveUpStayFinished(t *testing.T) {
	c, _, admin := opened(t)
	const ended = `UPDATE ops.jobs SET status = $1, document = document || jsonb_build_object('status', $1::text, 'last_error', $2::text)
WHERE document ->> 'type' = 'AGENT_MESSAGE' AND document #>> '{payload,item_id}' = $3 AND document #>> '{payload,kind}' <> 'COMPLETION_REMINDER'`
	patch(t, admin, ended, "FAILED", "ConnectError: refused", "ITM-SEED-queued")
	patch(t, admin, ended, "EXPIRED", "", "ITM-SEED-added")
	convert(t, c)
	same(t, admin, `SELECT item_id || ' ' || status || ' ' || coalesce(outcome, '-') FROM tank.items WHERE item_id IN ('ITM-SEED-queued', 'ITM-SEED-added') ORDER BY 1`,
		"ITM-SEED-added EXPIRED -|ITM-SEED-queued FAILED ConnectError")
	same(t, admin, `SELECT status FROM tank.items WHERE item_id = 'ITM-SEED-unfinished'`, "NEW")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestOldItemsWhoseJobIsPrunedAreNotNewsAgain(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `DELETE FROM ops.jobs WHERE document #>> '{payload,item_id}' IN ('ITM-SEED-added', 'ITM-SEED-unfiltered', 'ITM-SEED-unrouted')`)
	patch(t, admin, `UPDATE ingest.source_items SET document = document || '{"observed_at": "2026-11-20T00:00:00Z"}', observed_at = '2026-11-20T00:00:00Z'
WHERE storage_key IN ('ITM-SEED-added', 'ITM-SEED-unfiltered', 'ITM-SEED-bypassed', 'ITM-SEED-unfinished')`)
	report := convert(t, c)
	same(t, admin, `SELECT substr(item_id, 10) || ' ' || status || ' ' || coalesce(outcome, '-') FROM tank.items
WHERE item_id IN ('ITM-SEED-added', 'ITM-SEED-unfiltered', 'ITM-SEED-bypassed', 'ITM-SEED-unfinished', 'ITM-SEED-unrouted') ORDER BY 1`,
		"added EXPIRED -|bypassed EXPIRED -|unfiltered EXPIRED -|unfinished NEW -|unrouted NEW -")
	expect(t, report.LeftOut, []damage{{"ingest.source_items", "", "", "no job continues it"}})
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestForwardWhosePromptWasNotSentIsHandledAgain(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE ops.telegram_messages SET status = 'RECEIVED', document = document || '{"status": "RECEIVED", "attempts": 1, "last_error": "HTTPStatusError", "retry_at": 1798076520.25}' WHERE storage_key = '77:25'`)
	patch(t, admin, `UPDATE "out".deliveries SET status = 'FAILED', document = document || '{"status": "FAILED"}' WHERE storage_key = 'DLV-SEED-prompt-25'`)
	convert(t, c)
	same(t, admin, `SELECT status || ' ' || attempts || ' ' || to_char(next_attempt_at AT TIME ZONE 'UTC', 'HH24:MI:SS') FROM tank.telegram_messages WHERE dedup_key = 'in:77:25'`, "NEW 1 01:42:01")
	same(t, admin, `SELECT count(*)::text FROM tank.telegram_messages a JOIN tank.telegram_messages q ON a.dedup_key = 'answer:' || q.id || ':0' WHERE q.dedup_key = 'in:77:25'`, "0")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestForwardWhosePromptWasSentIsSettled(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE ops.telegram_messages SET status = 'RECEIVED', document = document || '{"status": "RECEIVED"}' WHERE storage_key = '77:25'`)
	convert(t, c)
	same(t, admin, `SELECT status FROM tank.telegram_messages WHERE dedup_key = 'in:77:25'`, "HANDLED")
}

func TestNoticeOfUnknownOutcomeIsNotSentAgain(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE "out".deliveries SET status = 'GENERATED', message_ref = NULL, document = (document - 'message_ref') || '{"status": "GENERATED"}' WHERE storage_key = 'DLV-SEED-notice-13'`)
	convert(t, c)
	same(t, admin, `SELECT status FROM tank.telegram_messages WHERE dedup_key = 'in:77:13'`, "REFUSED")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestNoticeThatWasNotSentIsSentByTheNewService(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `INSERT INTO "out".deliveries SELECT (jsonb_populate_record(d, jsonb_build_object('id', 200000 + n, 'storage_key', 'DLV-NOTICE-' || n, 'status', s, 'message_ref', NULL,
'document', (d.document - 'message_ref') || jsonb_build_object('status', s)))).* FROM "out".deliveries d, (VALUES (1, 'GENERATED'), (2, 'FAILED')) v (n, s) WHERE storage_key = 'DLV-SEED-notice-13'`)
	patch(t, admin, `DELETE FROM "out".deliveries WHERE storage_key = 'DLV-SEED-notice-13'`)
	convert(t, c)
	same(t, admin, `SELECT status FROM tank.telegram_messages WHERE dedup_key = 'in:77:13'`, "NEW")
}

func TestForwardWhoseQuestionIsStoredIsNotAskedAbout(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE ops.telegram_messages SET document = jsonb_set(document, '{message,forward_origin}', '{"type": "user"}') WHERE storage_key = '77:10'`)
	patch(t, admin, `UPDATE "out".user_questions SET document = document || '{"forwarded_message_id": 10}' WHERE document ->> 'reply_to_message_id' = '20'`)
	convert(t, c)
	same(t, admin, `SELECT status || ' ' || session_id FROM tank.telegram_messages WHERE dedup_key = 'in:77:10'`, "HANDLED sesn_seed_newer")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}
