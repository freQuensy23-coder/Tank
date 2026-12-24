//go:build integration

package write_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const itemStates = `SELECT concat_ws(' ', status, coalesce(outcome, '-')) FROM tank.items WHERE item_id = @id`

func TestRecordEventWritesEverythingOnce(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	result := w.ok("A", item, "record_event", extraction(
		claims(claim("STATE", "APPROVED", "It is approved."), claim("FACT", "", "It pays.", `"verified": false`,
			`"verification_missing": "no filing"`)),
		`"token_ids": ["uniswap:UNI"], "token_names": ["ZZZQ"], "entities": [{"name": "Acme Labs", "role": "ACTOR"}]`,
		`"next_milestone": {"kind": "Vote", "due_at": "2026-12-30", "source_id": "S15"}`))
	if _, shown := result["event_id"]; shown {
		t.Fatal("the model sees no event id")
	}
	id := w.eventOf("A")
	s := w.load(id)
	same(t, w.list(`SELECT row_to_json(e)::text FROM (SELECT statement, token_ids, entities, lifecycle, stage, stage_verified,
certainty, certainty_reason, freshness, event_time, public_precision, class, assessment, reviews FROM tank.events) e`),
		`{"statement":"Protocol launches","token_ids":["uniswap:UNI","UNRESOLVED:ZZZQ"],"entities":[{"role": "ACTOR", `+
			`"entity_id": "UNRESOLVED:Acme Labs"}],"lifecycle":"OPEN","stage":"APPROVED","stage_verified":true,"certainty":"HIGH",`+
			`"certainty_reason":"Official post","freshness":"FRESH","event_time":null,"public_precision":"EXACT","class":null,`+
			`"assessment":null,"reviews":[]}`)
	same(t, s.Event.KnownAt, testkit.Now())
	same(t, s.Event.LastNewsAt, testkit.Now())
	reading := s.Readings[0]
	same(t, []any{len(s.Readings), reading.Link, reading.ItemID, *reading.StageAfter, len(reading.Facts)},
		[]any{1, "ORIGIN", item, "APPROVED", 2})
	same(t, *reading.PublicBasis, "Company post\nchecked sources: https://example.org/a\nfailed checks: no filing\n"+
		"timing confidence: HIGH")
	same(t, reading.Facts[1].ID, reading.ReadingID+".2")
	watch := s.Watches[0]
	same(t, []any{len(s.Watches), watch.Kind, watch.Origin, watch.Status, watch.Text, *watch.SourceID},
		[]any{1, "MILESTONE", "ANALYST", "ARMED", "Vote", "S15"})
	same(t, timeprec.ISO(*watch.DueAt)+" "+timeprec.ISO(watch.ExpiresAt), "2026-12-30T00:00:00Z 2026-12-30T02:00:00Z")
	same(t, w.list(itemStates, "id", item), "DONE -")
	same(t, w.cards.taken(), "event "+id)
}

func TestNoEventFinishesTheItem(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	result := w.ok("A", item, "record_event", extraction(`"is_event": false, "no_event_reason": "A recap"`))
	same(t, result["is_event"], false)
	same(t, w.list(itemStates, "id", item), "DONE NO_EVENT: A recap")
	same(t, w.list(`SELECT event_id FROM tank.events`), "")
	same(t, w.cards.taken(), "item "+item)
	w.ok("A", item, "record_event", extraction(`"is_event": false, "no_event_reason": "Second reason"`))
	same(t, w.list(itemStates, "id", item), "DONE NO_EVENT: Second reason")
	w.ok("A", item, "record_event", extraction())
	same(t, w.list(itemStates, "id", item), "DONE -")
}

func TestTwoRecordEventsAtOnceGiveOneEvent(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	calls := []contracts.ToolCall{
		w.call("A", item, "record_event", extraction()), w.call("A", item, "record_event", extraction()),
	}
	results := make([]contracts.ToolResult, len(calls))
	failures := make([]error, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Go(func() { results[i], failures[i] = w.dispatch(call) })
	}
	group.Wait()
	must(t, errors.Join(failures...))
	bound := 0
	for _, result := range results {
		if strings.Contains(result.Text, "EVENT_ALREADY_BOUND") {
			bound++
		}
	}
	same(t, bound, 1)
	same(t, w.list(`SELECT count(*)::text FROM tank.events`), "1")
	same(t, w.list(`SELECT count(*)::text FROM tank.event_items`), "1")
	same(t, w.eventOf("A"), w.list(`SELECT event_id FROM tank.events`))
}

func TestARefusedExtractionWritesNothing(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	w.refused("A", item, "record_event", extraction(`"entities": [{"role": "ACTOR", "name": " "}]`),
		"Name each entity by its registry entity_id or, outside the registry, by its name")
	w.refused("A", item, "record_event", extraction(claims(claim("STATE", "REJECTED", "No.",
		`"approval_dependency": {"scope": "EVENT", "token_ids": [], "claim_ids": []}`))),
		"Approval rejection requires an explicit evidenced thesis dependency")
	same(t, w.list(`SELECT event_id FROM tank.events`), "")
	same(t, w.list(itemStates, "id", item), "WITH_AGENT -")
	same(t, w.eventOf("A"), "")
}

func TestEventTimeStaysNullForADateWithoutTime(t *testing.T) {
	w := newWorld(t)
	first, second := w.item(1, "S01"), w.item(2, "S01")
	dated := w.record("A", first, `"event_time": {"value": "2026-12-23", "precision": "EXACT", "quote": null}`)
	timed := w.record("B", second, `"event_time": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": null}`)
	const happened = `SELECT coalesce((event_time AT TIME ZONE 'UTC')::text, 'NULL') FROM tank.events WHERE event_id = @id`
	same(t, w.list(happened, "id", dated), "NULL")
	same(t, w.list(happened, "id", timed), "2026-12-23 10:00:00")
}

func TestPort_test_snapshot_vote_end_creates_single_canonical_milestone_after_extraction(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S24")
	w.exec(`UPDATE tank.items SET meta = '{"end": "2026-12-28T12:00:00Z", "end_prec": "EXACT"}'`)
	id := w.record("A", item, claims(claim("STATE", "PROPOSED", "Vote is open.")),
		`"next_milestone": {"kind": "Vote", "due_at": "2026-12-30", "source_id": "S15"}`)
	same(t, w.list(`SELECT concat_ws(' ', text, source_id, due_at AT TIME ZONE 'UTC') FROM tank.watches WHERE event_id = @id`,
		"id", id), "Snapshot vote ends S24 2026-12-28 12:00:00")
}

func TestPort_test_observation_and_source_completion_are_atomic(t *testing.T) {
	w := newWorld(t)
	first, second := w.item(1, "S01"), w.item(2, "S01")
	id := w.record("A", first)
	w.exec(`UPDATE tank.items SET status = 'WITH_AGENT', session_id = 'A' WHERE item_id = $1`, second)
	before := w.load(id)
	w.cards.fail = errors.New("the card store is down")
	result, err := w.dispatch(w.call("A", second, "add_observation", observation("CORROBORATION")))
	must(t, err)
	same(t, result.Status, rows.ToolError)
	w.cards.fail = nil
	unchanged(t, w.load(id), before)
	same(t, w.list(itemStates, "id", second), "WITH_AGENT -")
	shown := w.ok("A", second, "add_observation", observation("CORROBORATION"))
	same(t, shown["link_type"], "CORROBORATION")
	same(t, len(w.load(id).Readings), 2)
	same(t, w.list(itemStates, "id", second), "DONE -")
	same(t, w.load(id).Event.Lifecycle, "OPEN")
}

func TestObservationMovesTheStageAndReopens(t *testing.T) {
	w := newWorld(t)
	first, second, third := w.item(1, "S01"), w.item(2, "S01"), w.item(3, "S01")
	id := w.record("A", first, claims(claim("STATE", "PROPOSED", "It is proposed.")))
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED', last_news_at = $1::timestamptz - interval '8 days'`, testkit.Now())
	w.ok("A", second, "add_observation", observation("CORROBORATION", claims(claim("FACT", "", "Same."))))
	same(t, w.load(id).Event.Lifecycle, "CLOSED")
	old := w.load(id).Readings[0].Facts[0].ID
	shown := w.ok("A", third, "add_observation", observation("CONTRADICTION",
		claims(claim("STATE", "PAUSED", "It is paused."), claim("STATE", "LIVE", "It is live.", `"supersedes_claim_ids": ["`+old+`"]`)),
		`"certainty": "LOW", "certainty_reason": "Two versions"`))
	same(t, shown["event_state"], "LIVE")
	same(t, len(shown["contradictions"].([]any)), 1)
	s := w.load(id)
	same(t, []any{s.Event.Lifecycle, s.Event.LastNewsAt, s.Event.Stage, *s.Event.NegativeMarker, s.Event.Certainty,
		*s.Event.CertaintyReason}, []any{"OPEN", testkit.Now(), "LIVE", "PAUSED", "LOW", "Two versions"})
	found := eventdom.Contradictions(s)
	same(t, []any{len(found), found[0].Text, found[1].Text}, []any{2, "PAUSED", "Contradicting observation"})
	same(t, eventdom.Claims(s)[3].Supersedes, []string{old})
	w.refused("A", third, "add_observation", observation("DENIAL"), "DENIAL requires accepted primary evidence")
	w.ok("A", third, "add_observation", observation("DENIAL", claims(claim("FACT", "", "It is false."))))
	same(t, w.load(id).Event.Lifecycle, "INVALIDATED")
}

func TestAClaimThatLooksLikeAnOutcomeStaysAClaim(t *testing.T) {
	w := newWorld(t)
	first, second := w.item(1, "S01"), w.item(2, "S01")
	id := w.record("A", first)
	w.ok("A", second, "add_observation", observation("DENIAL",
		claims(claim("MILESTONE", "", "The vote was called off.", `"predicate": "milestone_outcome"`))))
	s := w.load(id)
	same(t, s.Event.Lifecycle, "INVALIDATED")
	last := eventdom.Claims(s)[len(eventdom.Claims(s))-1]
	same(t, last.Predicate, "milestone_outcome")
}

func TestPort_test_rejected_approval_only_exits_call_with_explicit_evidenced_dependency(t *testing.T) {
	w := newWorld(t)
	first, second := w.item(1, "S01"), w.item(2, "S01")
	id := w.record("A", first, claims(claim("RELATION", "", "Fees reach the token."), claim("FACT", "", "A fact.")))
	facts := w.load(id).Readings[0].Facts
	rejected := func(evidence, tokens string) string {
		return observation("STATE_UPDATE", claims(claim("STATE", "REJECTED", "It is rejected.",
			`"approval_dependency": {"scope": "TOKEN", "token_ids": [`+tokens+`], "claim_ids": ["`+evidence+`"]}`)))
	}
	w.refused("A", second, "add_observation", rejected(facts[1].ID, `"uniswap:UNI"`),
		"Thesis dependency must cite accepted causal relation claims from this event")
	w.refused("A", second, "add_observation", rejected(facts[0].ID, ""), "Token dependency requires token targets")
	shown := w.ok("A", second, "add_observation", rejected(facts[0].ID, `"uniswap:UNI"`))
	same(t, len(shown["contradictions"].([]any)), 0)
	s := w.load(id)
	if !eventdom.Fatal(s, "uniswap:UNI") || eventdom.Fatal(s, "aave:AAVE") {
		t.Fatal("only the named token is affected")
	}
}

func TestPort_test_milestone_official_outcome_quote_clears_pending_and_preserves_history(t *testing.T) {
	w := newWorld(t)
	first, page := w.item(1, "S01"), w.item(2, "WEB")
	id := w.record("A", first, `"next_milestone": {"kind": "Vote", "due_at": "2026-12-24T00:05:00Z", "source_id": "S15"}`)
	w.exec(`UPDATE tank.watches SET status = 'FIRED', fired_at = $1`, testkit.Now())
	proof := observation("STATE_UPDATE", claims(claim("FACT", "", "The vote passed.")),
		`"milestone_outcome": {"outcome": "Passed", "quote": "The vote passed."}`, `"item_id": "`+page+`"`)
	w.exec(`UPDATE tank.items SET status = 'EVIDENCE', url = 'https://blog.uniswap.org/vote',
meta = '{"evidence_kind": "SEARCH_RESULT"}' WHERE item_id = $1`, page)
	w.ok("A", "", "add_observation", proof)
	same(t, w.load(id).Watches[0].Status, "FIRED")
	w.exec(`UPDATE tank.items SET meta = '{"evidence_kind": "FETCHED_PAGE"}' WHERE item_id = $1`, page)
	shown := w.ok("A", "", "add_observation", proof)
	same(t, len(shown["accepted_claims"].([]any)), 1)
	s := w.load(id)
	same(t, s.Watches[0].Status, "CONFIRMED")
	fact := eventdom.MilestoneFact(s, s.Watches[0])
	same(t, fact.Object+" "+fact.Evidence[0].Quote+" "+fact.Evidence[0].ItemID, "Passed The vote passed. "+page)
	same(t, len(eventdom.Claims(s)), 2)
	same(t, w.list(itemStates, "id", page), "EVIDENCE -")
	view := eventdom.EventView(s, eventdom.Derived{})
	same(t, view["next_milestone"], nil)
	same(t, len(view["milestone_resolutions"].([]any)), 1)
}

func TestPort_test_observation_uses_explicit_certainty_not_automatic_primary_promotion(t *testing.T) {
	w := newWorld(t)
	first, second, third := w.item(1, "S01"), w.item(2, "S01"), w.item(3, "S01")
	official := claims(claim("STATE", "LIVE", "It is live."))
	id := w.record("A", first, official, `"certainty": "MEDIUM"`)
	w.ok("A", second, "add_observation", observation("CORROBORATION", official))
	same(t, w.load(id).Event.Certainty, "MEDIUM")
	w.ok("A", third, "add_observation", observation("CORROBORATION", official,
		`"certainty": "LOW", "certainty_reason": "Agent revised confidence"`))
	event := w.load(id).Event
	same(t, event.Certainty+" "+*event.CertaintyReason, "LOW Agent revised confidence")
}
