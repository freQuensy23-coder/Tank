//go:build integration

package pg

import (
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestAQuestionWhoseMessageIsLostIsStillAnswered(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `DELETE FROM ops.telegram_messages WHERE storage_key = '77:20'`)
	convert(t, c)
	same(t, admin, `SELECT status || ' ' || chat_id || ' ' || message_id || ' ' || (content #>> '{message,text}') || ' ' || session_id FROM tank.telegram_messages WHERE dedup_key = 'in:77:20'`,
		"HANDLED 77 20 Question 20 sesn_seed_newer")
	same(t, admin, `SELECT count(*)::text FROM tank.agent_messages m JOIN tank.telegram_messages q ON m.dedup_key = 'telegram:' || q.id WHERE q.dedup_key = 'in:77:20' AND m.seq IS NULL`, "1")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestSeveralMergesIntoOneEventAreSeparateInputs(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE evt.events SET document = document || '{"merged_into": "EVT-SEED-survivor"}' WHERE storage_key = 'EVT-SEED-absorbedearlier'`)
	patch(t, admin, `UPDATE ingest.source_items SET document = document || '{"route": {"decision": "ADDED", "event_id": "EVT-SEED-absorbedearlier"}}' WHERE storage_key = 'ITM-SEED-first'`)
	patch(t, admin, `UPDATE ingest.source_items SET document = document || '{"route": {"decision": "ADDED", "event_id": "EVT-SEED-absorbed"}}' WHERE storage_key = 'ITM-SEED-moved'`)
	patch(t, admin, `INSERT INTO ops.jobs SELECT (jsonb_populate_record(j, jsonb_build_object('storage_key', 'JOB-SECOND', 'job_id', 'JOB-SECOND', 'idem_key', 'merge:OBS-SEED-first',
'document', j.document || jsonb_build_object('job_id', 'JOB-SECOND', 'idem_key', 'merge:OBS-SEED-first', 'payload', (j.document -> 'payload') || '{"item_id": "ITM-SEED-first"}')))).*
FROM ops.jobs j WHERE document ->> 'idem_key' = 'merge:OBS-SEED-moved'`)
	convert(t, c)
	same(t, admin, `SELECT dedup_key || ' ' || (content #>> '{payload,reading_ids}') FROM tank.agent_messages WHERE dedup_key LIKE 'merge:%' ORDER BY dedup_key COLLATE "C"`,
		`merge:EVT-SEED-absorbed ["OBS-SEED-moved"]|merge:EVT-SEED-absorbedearlier ["OBS-SEED-first"]`)
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestCoarseTimesStayCoarse(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE evt.events SET document = document || '{"public_at": "2026-12-23T00:00:00Z", "public_at_prec": "DAY"}' WHERE storage_key = 'EVT-SEED-open'`)
	patch(t, admin, `UPDATE ingest.source_items SET document = document || '{"published_at": "2026-12-23T10:00:00Z", "published_at_precision": "HOUR", "published_prec": "HOUR"}' WHERE storage_key = 'ITM-SEED-open'`)
	patch(t, admin, `UPDATE ingest.source_items SET document = document || '{"published_at": "2026-12-23T00:00:00Z", "published_at_precision": "DAY", "published_prec": "DAY"}' WHERE storage_key = 'ITM-SEED-first'`)
	patch(t, admin, `UPDATE out.alerts SET document = jsonb_set(document, '{card_struct,event}', coalesce(document #> '{card_struct,event}', '{}') || '{"public_at_prec": "BUCKET(1d)"}') WHERE document ->> 'event_id' = 'EVT-SEED-open'`)
	convert(t, c)
	same(t, admin, `SELECT DISTINCT evidence #>> '{event,public_precision}' FROM tank.cards WHERE event_id = 'EVT-SEED-open'`, "DAY")
	same(t, admin, `SELECT public_precision FROM tank.events WHERE event_id = 'EVT-SEED-open'`, "DAY")
	same(t, admin, `SELECT published_precision FROM tank.items WHERE item_id IN ('ITM-SEED-first', 'ITM-SEED-open') ORDER BY item_id`, "DAY|HOUR")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestHashesOfTheFirstVersionForEntriesWithoutTextAreAccepted(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, `UPDATE ingest.source_items SET content_hash = encode(sha256(''), 'hex'), document = document || jsonb_build_object('content_hash', encode(sha256(''), 'hex'), 'title', '', 'text', '')
WHERE storage_key = 'ITM-SEED-noevent'`)
	convert(t, c)
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestLargeFieldsOfItemsAreNotHeldInMemory(t *testing.T) {
	c, s, admin := opened(t)
	olddb.Exec(t, admin, `UPDATE ingest.source_items SET document = document || jsonb_build_object('media', jsonb_build_array(repeat('m', 200000)))
WHERE storage_key = 'ITM-SEED-open'`)
	old, err := readArchive(testkit.Context(t), s, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range old.items {
		if raw, err := json.Marshal(item); err != nil || len(raw) > 5000 {
			t.Errorf("%v takes %d bytes in the plan: %v", item["item_id"], len(raw), err)
		}
	}
}
