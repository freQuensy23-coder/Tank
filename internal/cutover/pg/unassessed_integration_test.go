//go:build integration

package pg

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const waitingAssessment = `SELECT m.dedup_key || ' ' || s.event_id || ' ' || s.reminders_sent || ' ' || (m.content #>> '{payload,missing}') || ' ' || (m.content #>> '{payload,event_id}')
|| ' ' || (m.content #>> '{payload,item_id}') || ' ' || (m.content #>> '{payload,reminded_kind}') FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
WHERE m.session_id = 'sesn_seed_unjudged' AND m.seq IS NULL`

func unjudged(t *testing.T, admin *pgx.Conn, checked bool, reminders int) {
	t.Helper()
	patch(t, admin, `INSERT INTO evt.events SELECT (jsonb_populate_record(e, jsonb_build_object('storage_key', 'EVT-SEED-unjudged', 'event_id', 'EVT-SEED-unjudged', 'current_ems_id', NULL,
'lifecycle', 'DETECTED', 'document', e.document || '{"event_id": "EVT-SEED-unjudged", "current_ems_id": null, "lifecycle": "DETECTED"}'))).* FROM evt.events e WHERE storage_key = 'EVT-SEED-survivor'`)
	patch(t, admin, `INSERT INTO ops.agent_sessions SELECT (jsonb_populate_record(s, jsonb_build_object('storage_key', 'sesn_seed_unjudged', 'session_id', 'sesn_seed_unjudged', 'event_id', 'EVT-SEED-unjudged', 'item_id', 'ITM-SEED-noevent',
'document', s.document || jsonb_build_object('session_id', 'sesn_seed_unjudged', 'event_id', 'EVT-SEED-unjudged', 'item_id', 'ITM-SEED-noevent', 'completion_reminders_sent', $1::int,
'message_log', jsonb_build_array(jsonb_build_object('message_id', 'm1', 'completion_checked', $2::boolean, 'payload', jsonb_build_object('kind', 'ITEM_ADDED', 'item_id', 'ITM-SEED-noevent'))))))).*
FROM ops.agent_sessions s WHERE storage_key = 'sesn_seed_newer'`, reminders, checked)
}

func TestAReminderOfAMissingAssessmentIsKept(t *testing.T) {
	c, _, admin := opened(t)
	unjudged(t, admin, true, 2)
	patch(t, admin, `INSERT INTO ops.jobs SELECT (jsonb_populate_record(j, jsonb_build_object('storage_key', 'JOB-ASSESS', 'job_id', 'JOB-ASSESS', 'idem_key', 'assess',
'document', j.document || jsonb_build_object('job_id', 'JOB-ASSESS', 'idem_key', 'assess', 'payload', (j.document -> 'payload') || '{"session_id": "sesn_seed_unjudged", "item_id": "ITM-SEED-noevent",
"event_id": "EVT-SEED-unjudged", "missing": "ASSESSMENT", "reminder": 2, "reminded_kind": "ITEM_ADDED"}')))).* FROM ops.jobs j WHERE document #>> '{payload,kind}' = 'COMPLETION_REMINDER'`)
	convert(t, c)
	same(t, admin, waitingAssessment, "reminder:2 EVT-SEED-unjudged 2 ASSESSMENT EVT-SEED-unjudged ITM-SEED-noevent ITEM_ADDED")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestAnEventWhoseTurnWasCutIsStillAssessed(t *testing.T) {
	c, _, admin := opened(t)
	unjudged(t, admin, false, 1)
	convert(t, c)
	same(t, admin, waitingAssessment, "reminder:2 EVT-SEED-unjudged 2 ASSESSMENT EVT-SEED-unjudged ITM-SEED-noevent ITEM_ADDED")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestAnEventTheAgentLeftUnassessedIsNotRaisedAgain(t *testing.T) {
	for _, reminders := range []int{0, 3} {
		c, _, admin := opened(t)
		unjudged(t, admin, reminders == 0, reminders)
		convert(t, c)
		same(t, admin, waitingAssessment, "")
	}
}

func TestAnEventIsNotRemindedOfWhileItsItemIsUnfinished(t *testing.T) {
	c, _, admin := opened(t)
	unjudged(t, admin, false, 1)
	patch(t, admin, `DELETE FROM ops.jobs WHERE document #>> '{payload,item_id}' = 'ITM-SEED-unfinished'`)
	patch(t, admin, `UPDATE ops.agent_sessions SET document = jsonb_set(document, '{message_log,1}', '{"message_id": "m2", "requested_at": "2026-12-24T01:40:00Z", "payload": {"kind": "ITEM_ADDED", "item_id": "ITM-SEED-unfinished"}}')
WHERE storage_key = 'sesn_seed_unjudged'`)
	convert(t, c)
	same(t, admin, waitingAssessment, "")
	patch(t, admin, `INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content, created_at) VALUES ('sesn_seed_unjudged', 1, 'INPUT', 'item:seen', 2, '{"payload": {}}', now())`)
	if _, err := c.Resume(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	same(t, admin, `SELECT dedup_key || ' ' || (content #>> '{payload,item_id}') FROM tank.agent_messages WHERE session_id = 'sesn_seed_unjudged' AND seq IS NULL`, "reminder:2 ITM-SEED-unfinished")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}
