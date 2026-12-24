//go:build integration

package write_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) feeds(sources ...string) {
	w.t.Helper()
	for _, source := range sources {
		w.exec(`INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ($1, 'f', '{}')`, source)
	}
}

func TestPort_test_assessment_escalates_all_official_sources_in_consumer_table(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	id := w.record("A", item, `"token_ids": ["uniswap:UNI"]`)
	registry, err := w.env.Gen.YAML("registry")
	must(t, err)
	var official []string
	for _, value := range record.List(registry, "entities") {
		if row := value.(record.Record); row["entity_id"] == "uniswap" {
			official = record.Strings(row, "official_sources")
		}
	}
	if len(official) == 0 {
		t.Fatal("the registry names no official source of Uniswap")
	}
	w.feeds(official...)
	w.feeds("S99")
	const raised = `SELECT source_id FROM tank.feeds WHERE fast_until = @until ORDER BY source_id COLLATE "C"`
	w.ok("A", item, "set_assessment", assessment("MATERIAL"))
	same(t, w.list(raised, "until", testkit.Now().Add(2*time.Hour)), "")
	same(t, w.load(id).Event.MajorAt, nil)
	w.ok("A", item, "set_assessment", assessment("MAJOR"))
	slices.Sort(official)
	want := ""
	for i, source := range official {
		if i > 0 {
			want += " | "
		}
		want += source
	}
	same(t, w.list(raised, "until", testkit.Now().Add(2*time.Hour)), want)
	same(t, *w.load(id).Event.MajorAt, testkit.Now())
}

func TestStructuralShockAsksForAFirstCard(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	id := w.record("A", item)
	shown := w.ok("A", item, "set_assessment", assessment("STRUCTURAL_SHOCK"))
	same(t, []any{shown["class"], shown["partial_required"], shown["first_card_deadline"], shown["cutoff"]},
		[]any{"STRUCTURAL_SHOCK", true, "2026-12-24T00:03:00Z", "2026-12-24T00:00:00Z"})
	same(t, *w.load(id).Event.Class, "STRUCTURAL_SHOCK")
	w.env.Clock.Advance(time.Hour)
	w.ok("A", item, "set_assessment", assessment("LOW"))
	event := w.load(id).Event
	same(t, []any{*event.Class, *event.MajorAt, event.Assessment.AssessedAt},
		[]any{"LOW", testkit.Now(), "2026-12-24T01:00:00Z"})
}

func (w *world) mapped(changes ...string) (id, evidence string) {
	w.t.Helper()
	item := w.item(1, "S01")
	id = w.record("A", item, append(changes, claims(claim("STATE", "LIVE", "It is live.")))...)
	return id, w.load(id).Readings[0].Facts[0].ID
}

func TestAffectedTokensAreNotMentioned(t *testing.T) {
	w := newWorld(t)
	id, evidence := w.mapped(`"token_ids": ["uniswap:UNI"]`)
	w.ok("A", "", "set_assessment", assessment("MATERIAL",
		`"capture_chains": [`+chain("aave:AAVE", evidence, 8)+`]`))
	shown := w.ok("A", "", "set_beneficiaries", beneficiaries(
		edge("aave:AAVE", "SECONDARY", evidence, 8), edge("curve:CRV", "PRIMARY", evidence, 4)))
	same(t, len(shown["analysis_set"].([]any)), 2)
	event := w.load(id).Event
	same(t, eventdom.Mentioned(event), []string{"uniswap:UNI"})
	same(t, event.TokenIDs, []string{"uniswap:UNI", "aave:AAVE", "curve:CRV"})
	same(t, event.Assessment.AddedTokenIDs, []string{"aave:AAVE"})
	same(t, event.Beneficiaries.AddedTokenIDs, []string{"aave:AAVE", "curve:CRV"})
	same(t, event.Beneficiaries.AnalysisSet, []string{"curve:CRV", "aave:AAVE"})
	same(t, []any{event.Beneficiaries.Edges[0]["capture_class"], event.Beneficiaries.Edges[0]["credible"]}, []any{"DIRECT", true})
	w.ok("A", "", "set_beneficiaries", beneficiaries())
	event = w.load(id).Event
	same(t, event.TokenIDs, []string{"uniswap:UNI", "aave:AAVE"})
	same(t, eventdom.Mentioned(event), []string{"uniswap:UNI"})
}

func TestEdgesOfTokensStillInUseAreKept(t *testing.T) {
	w := newWorld(t)
	id, evidence := w.mapped()
	tokens := []string{"uniswap:UNI", "aave:AAVE", "curve:CRV", "1inch:1INCH"}
	var edges []string
	for _, token := range tokens {
		edges = append(edges, edge(token, "PRIMARY", evidence, 4))
	}
	w.ok("A", "", "set_beneficiaries", beneficiaries(edges...))
	w.card(id, tokens[0])
	w.openCall(id, tokens[1])
	w.exec(`INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, fired_at, consumed_at, created_at)
VALUES ('CND-1', $1::text, $2, 'METRIC', 'DECISION', 'x', '{}', $4, 'ARMED', NULL, NULL, $4),
	('CND-2', $1::text, $3, 'METRIC', 'DECISION', 'x', '{}', $4, 'FIRED', $4, $4, $4)`,
		id, tokens[2], tokens[3], w.env.Clock.Now())
	current := func() string {
		return w.list(`SELECT concat_ws(' ', e->>'token_id', e->>'current') FROM tank.events,
jsonb_array_elements(beneficiaries->'edges') WITH ORDINALITY AS x(e, n) ORDER BY n`)
	}
	before := w.load(id)
	w.refused("A", "", "set_beneficiaries", `{"edges": []}`,
		"Layer ISSUER_PRODUCT requires NONE/UNKNOWN reason for no credible SECONDARY")
	unchanged(t, w.load(id), before)
	shown := w.ok("A", "", "set_beneficiaries", beneficiaries())
	same(t, len(shown["analysis_set"].([]any)), 0)
	same(t, current(), "uniswap:UNI false | aave:AAVE false | curve:CRV false")
	w.ok("A", "", "set_beneficiaries", beneficiaries(edge(tokens[1], "PRIMARY", evidence, 4)))
	same(t, current(), "aave:AAVE true | uniswap:UNI false | curve:CRV false")
	w.exec(`UPDATE tank.watches SET status = 'CANCELLED'`)
	w.ok("A", "", "set_beneficiaries", beneficiaries())
	same(t, current(), "aave:AAVE false | uniswap:UNI false")
}

func TestWritesNeedTheClaimsOfTheEvent(t *testing.T) {
	w := newWorld(t)
	_, evidence := w.mapped()
	other := w.item(2, "S01")
	w.record("B", other)
	w.refused("B", "", "set_beneficiaries", beneficiaries(edge("uniswap:UNI", "PRIMARY", evidence, 4)), "claim")
	w.refused("A", "", "set_beneficiaries", beneficiaries(edge("uniswap:UNI", "SECONDARY", evidence, 10),
		edge("aave:AAVE", "LOSER", evidence, 4)[:1]+`"negative_thesis": {"mechanism": "x", "quote": "y", "claim_ids": ["`+
			evidence+`"]}, `+edge("aave:AAVE", "LOSER", evidence, 4)[1:]),
		"Negative thesis evidence applies only to a negative LOSER edge")
}

func TestToolsAreRefusedBeforeAnEvent(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	for tool, raw := range map[string]string{
		"add_observation": observation("CORROBORATION"), "set_assessment": assessment("LOW"),
		"set_beneficiaries": beneficiaries(),
	} {
		w.refused("A", item, tool, raw, "record it with record_event first")
	}
	w.refused("A", item, "merge_into", into("EVT-00000000000000000000000001"), "")
	same(t, w.list(`SELECT DISTINCT tool_status FROM tank.agent_messages`), string(rows.ToolRefused))
}

func TestPort_test_assessment_refuses_the_retired_criterion_fields(t *testing.T) {
	w := newWorld(t)
	id, evidence := w.mapped()
	for field, value := range map[string]string{
		"criterion": `"M2"`, "criterion_claim_id": `"` + evidence + `"`, "criterion_venue_id": `"binance"`,
		"structural_gates": `[{"gate": "G1", "satisfied": true, "evidence": ["` + evidence + `"]}]`,
	} {
		w.refused("A", "", "set_assessment", assessment("MAJOR", `"`+field+`": `+value), field)
	}
	same(t, w.load(id).Event.Class, nil)
}

func TestPort_test_stored_level_is_exactly_the_agent_level(t *testing.T) {
	w := newWorld(t)
	id, _ := w.mapped()
	for _, class := range []string{"LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"} {
		same(t, w.ok("A", "", "set_assessment", assessment(class))["class"], class)
		event := w.load(id).Event
		same(t, []any{*event.Class, event.Assessment.ClassReasons, event.Lifecycle}, []any{class, "[New flow]", "OPEN"})
	}
}

func TestWritersOfOneEventAtOnceLoseNothing(t *testing.T) {
	w := newWorld(t)
	id, evidence := w.mapped()
	items := []string{w.item(2, "S01"), w.item(3, "S01"), w.item(4, "S01")}
	calls := []contracts.ToolCall{
		w.call("A", "", "set_assessment", assessment("MAJOR")),
		w.call("A", "", "set_beneficiaries", beneficiaries(edge("uniswap:UNI", "PRIMARY", evidence, 4))),
	}
	for _, item := range items {
		calls = append(calls, w.call("A", item, "add_observation",
			observation("STATE_UPDATE", claims(claim("STATE", "MONEY_FLOWING", "Money flows.")))))
	}
	results, failures := make([]contracts.ToolResult, len(calls)), make([]error, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Go(func() { results[i], failures[i] = w.dispatch(call) })
	}
	group.Wait()
	must(t, errors.Join(failures...))
	for _, result := range results {
		same(t, result.Status, rows.ToolOK)
	}
	s := w.load(id)
	same(t, []any{len(s.Readings), s.Event.Stage, *s.Event.Class, len(s.Event.Beneficiaries.Edges)},
		[]any{4, "MONEY_FLOWING", "MAJOR", 1})
	raised := 0
	for _, reading := range s.Readings[1:] {
		if reading.StageAfter != nil {
			raised++
		}
	}
	same(t, raised, 1)
}
