//go:build integration

package pg

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type damage struct{ table, id, patch, reason string }

func apply(t *testing.T, admin *pgx.Conn, all []damage) {
	t.Helper()
	olddb.Exec(t, admin, `SET session_replication_role = replica`)
	for _, one := range all {
		table := pgx.Identifier(strings.SplitN(one.table, ".", 2)).Sanitize()
		tag, err := admin.Exec(testkit.Context(t), "UPDATE "+table+" SET document = document || $1::jsonb WHERE storage_key = $2", one.patch, one.id)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("%+v: %v, %d rows", one, err, tag.RowsAffected())
		}
	}
	olddb.Exec(t, admin, `RESET session_replication_role`)
}

func expect(t *testing.T, found []Finding, all []damage) {
	t.Helper()
	for _, one := range all {
		if one.reason != "" && !slices.ContainsFunc(found, func(f Finding) bool { return strings.Contains(f.Reason, one.reason) }) {
			t.Errorf("%s %s: no finding says %q", one.table, one.id, one.reason)
		}
	}
	if t.Failed() {
		for _, f := range found {
			t.Logf("%+v", f)
		}
	}
}

func TestDamagedRowsAreAllRefusedAtOnce(t *testing.T) {
	c, _, admin := opened(t)
	all := []damage{
		{"ingest.source_items", "ITM-SEED-skipped", `{"observed_at": null}`, "observed_at is missing"},
		{"ingest.source_items", "ITM-SEED-long", `{"external_id": "ext-media-twin", "relevance": {"decision": "MAYBE"}}`, "unknown relevance decision MAYBE"},
		{"ingest.source_items", "ITM-SEED-release", `{"external_id": ""}`, "external_id is missing"},
		{"ingest.source_items", "ITM-SEED-bypassed", `{"external_id": "ext-added"}`, "has the same source and external id"},
		{"ingest.source_items", "ITM-SEED-incomplete", `{"extraction_status": "LOST"}`, "unknown extraction_status LOST"},
		{"evt.events", "EVT-SEED-closed", `{"lifecycle": "ASLEEP"}`, "unknown lifecycle ASLEEP"},
		{"evt.events", "EVT-SEED-absorbedearlier", `{"merged_into": "EVT-GONE"}`, "it is merged into event EVT-GONE"},
		{"evt.event_observations", "OBS-SEED-first", `{"link_type": "FRIEND"}`, "unknown link type"},
		{"evt.event_observations", "OBS-SEED-moved", `{"item_id": "ITM-GONE"}`, "item ITM-GONE does not exist"},
		{"ana.contradictions", "CTR-SEED-kept", `{"type": "ODD"}`, "unknown type"},
		{"ana.watch_conditions", "CND-SEED-armed", `{"expires_at": null}`, "expires_at is missing"},
		{"ana.watch_conditions", "CND-SEED-rearmed", `{"token_id": null}`, "a market condition needs a token"},
		{"ana.watch_conditions", "CND-SEED-fired", `{"fired_at": null}`, "fired_at is missing"},
		{"ana.watch_conditions", "CND-SEED-review", `{"expr": {"review_at": "soon", "review_question": "?"}}`, "review_at is not a time"},
		{"ana.calls", "CAL-SEED-open", `{"opened_by_version": 77}`, "of its event does not exist"},
		{"ana.calls", "CAL-SEED-expired", `{"closed_by": "BORED", "opened_by_version": 2}`, "a closed call needs closed_at"},
		{"ops.agent_sessions", "sesn_seed_ended", `{"status": "TIRED"}`, "unknown status TIRED"},
		{"ops.agent_sessions", "sesn_seed_unnamed", `{"opened_at": null, "created_at": null}`, "opened_at is missing"},
		{"out.alerts", "ALR-SEED-open:1", `{"generated_at": null}`, "generated_at is missing"},
		{"out.alerts", "ALR-SEED-survivor:1", `{"kind": "POEM"}`, "unknown kind POEM"},
		{"out.alerts", "ALR-SEED-open:3", `{"version": 2}`, "has the same event and version"},
		{"qa.reviews", "REV-0", `{"at": null}`, "its time is missing"},
		{"reg.token_context", "ethereum:ETH", `{"updated_at": null}`, "updated_at is missing"},
	}
	apply(t, admin, all)
	before := contents(t, admin, newTables...)
	report, err := c.Check(testkit.Context(t))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, report.Refused, all)
	if _, err := c.Convert(testkit.Context(t)); err == nil || !strings.HasPrefix(err.Error(), "The old database holds rows that cannot be converted:\n") {
		t.Errorf("%v", err)
	}
	if after := contents(t, admin, newTables...); after != before {
		t.Errorf("a refused conversion wrote rows: %s", firstDifference(before, after))
	}
}

func TestIncompleteRowsAreConvertedAndNamed(t *testing.T) {
	c, _, admin := opened(t)
	all := []damage{
		{"ingest.source_items", "ITM-SEED-noevent", `{"extraction_reason": "NATIVE_TURN_COMPLETED_WITHOUT_OBSERVATION"}`, ""},
		{"ingest.source_items", "ITM-SEED-unfinished", `{"reanalysis_attempt": 3}`, ""},
		{"ingest.source_items", "ITM-SEED-open", `{"route": {"decision": "ADDED", "event_id": "EVT-GONE"}}`, "event EVT-GONE does not exist"},
		{"evt.claims", "CLM-SEED-first", `{"evidence": [{"item_id": "ITM-GONE", "quote": "Text"}], "approval_dependency": {"scope": "PENDING", "token_ids": ["a"], "claim_ids": ["b"]}}`, "item ITM-GONE does not exist"},
		{"ana.contradictions", "CTR-SEED-kept", `{"evidence": ["CLM-GONE", "CLM-SEED-moved"]}`, "fact CLM-GONE does not exist"},
		{"out.alerts", "ALR-SEED-survivor:1", `{"session_id": "sesn_gone", "decisions": ["DEC-GONE"]}`, "its session sesn_gone does not exist"},
		{"evt.events", "EVT-SEED-survivor", `{"next_milestone": {"kind": "Someday", "due_at": null, "status": "PENDING"}}`, "its next milestone has no time"},
		{"evt.events", "EVT-SEED-open", `{"entities": ["sec", {"entity_id": "ada", "role": "ISSUER"}]}`, ""},
	}
	apply(t, admin, all)
	report := convert(t, c)
	expect(t, report.LeftOut, all)
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
	for _, one := range []struct{ sql, want string }{
		{`SELECT status || ' ' || outcome FROM tank.items WHERE item_id = 'ITM-SEED-noevent'`, "FAILED AGENT_INCOMPLETE"},
		{`SELECT status || ' ' || (route ->> 'reanalysis') FROM tank.items WHERE item_id = 'ITM-SEED-unfinished'`, "NEW 3"},
		{`SELECT facts #>> '{0,approval_dependency,scope}' || ' ' || (facts #>> '{0,approval_dependency,token_ids,0}') || ' ' || (facts #>> '{0,approval_dependency,claim_ids,0}') FROM tank.event_items WHERE reading_id = 'OBS-SEED-first'`, "PENDING a b"},
		{`SELECT (session_id IS NULL)::text FROM tank.cards WHERE event_id = 'EVT-SEED-survivor'`, "true"},
		{`SELECT jsonb_array_length(entities)::text FROM tank.events WHERE event_id = 'EVT-SEED-open'`, "2"},
	} {
		if got := strings.Join(texts(t, admin, one.sql), "|"); got != one.want {
			t.Errorf("%s: got %q, want %q", one.sql, got, one.want)
		}
	}
}
