//go:build integration

package write_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	itemStates = `SELECT concat_ws(' ', status, coalesce(outcome, '-')) FROM tank.items WHERE item_id = @id`
	cardKinds  = `SELECT concat_ws(' ', c.kind, c.class, m.status) FROM tank.cards c JOIN tank.telegram_messages m
ON m.event_id = c.event_id AND m.card_version = c.version AND m.kind = 'CARD' ORDER BY c.event_id, c.version`
	cardTexts = `SELECT body ->> 'text' FROM tank.cards ORDER BY event_id, version`
)

func TestReportWritesTheEventAndItsCardOnce(t *testing.T) {
	w := newWorld(t)
	w.exec(`INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S15', 'a', '{}'), ('S01', 'a', '{}')`)
	item := w.item(1, "S01")
	w.session("A", item)
	result := w.ok("A", item, "report_event", report(
		`"entities": [{"name": "Acme Labs", "role": "ACTOR"}], "token_names": ["ZZZQ"], "stage": "APPROVED"`,
		`"not_confirmed": "the start date", "lead": "the contract with Acme"`,
		`"sources": [{"url": null, "quote": "It is approved.", "verified": true},
{"url": "https://blog.uniswap.org/launch", "quote": "We launch.", "verified": false}]`))
	same(t, []any{result["recorded"], result["published"], result["reason"], result["class"], result["event_state"], result["freshness"]},
		[]any{true, true, "QUEUED", "MAJOR", "APPROVED", "FRESH"})
	id := w.eventOf("A")
	same(t, w.list(`SELECT row_to_json(e)::text FROM (SELECT statement, token_ids, entities, lifecycle, stage, stage_verified,
certainty, freshness, public_precision, class, major_at IS NOT NULL AS major, assessment, beneficiaries FROM tank.events) e`),
		`{"statement":"Protocol launches.","token_ids":["uniswap:UNI","UNRESOLVED:ZZZQ"],"entities":[{"role": "ACTOR", `+
			`"entity_id": "UNRESOLVED:Acme Labs"}],"lifecycle":"OPEN","stage":"APPROVED","stage_verified":true,"certainty":"HIGH",`+
			`"freshness":"FRESH","public_precision":"EXACT","class":"MAJOR","major":true,"assessment":null,"beneficiaries":null}`)
	s := w.load(id)
	reading := s.Readings[0]
	same(t, []any{len(s.Readings), reading.Link, reading.ItemID, *reading.StageAfter, len(reading.Facts), *reading.PublicBasis},
		[]any{1, "ORIGIN", item, "APPROVED", 2, "Company post"})
	same(t, fmt.Sprintf("%+v", reading.Facts[1].Evidence), fmt.Sprintf("%+v", []rows.Citation{{
		ItemID: item, Quote: "We launch.", URL: "https://blog.uniswap.org/launch",
	}}))
	same(t, *reading.Facts[1].VerificationMissing, "the start date")
	same(t, w.list(itemStates, "id", item), "DONE -")
	same(t, w.list(cardKinds), "FIRST MAJOR PENDING")
	text := w.list(cardTexts)
	same(t, strings.Count(text, "\n"), 4)
	for _, part := range []string{"MAJOR · ", "Protocol launches.\nWhy it matters: Fees reach the token.\nNot confirmed: the start date\n",
		"deep report in about 30 minutes"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
	same(t, w.list(`SELECT source_id FROM tank.feeds WHERE fast_until IS NOT NULL`), "S15")
	same(t, w.cards.taken(), "event "+id)
}

func TestTheClassAndTheLeadDecideAboutTheFirstCard(t *testing.T) {
	w := newWorld(t)
	for i, c := range []struct{ changes, reason, header string }{
		{`"class": "SHOCK", "certainty": "LOW", "sources": [{"quote": "It is live.", "verified": false}]`, "QUEUED", "SHOCK, unconfirmed · "},
		{`"class": "MAJOR", "certainty": "LOW"`, "QUEUED", "MAJOR, unconfirmed · "},
		{`"class": "MATERIAL"`, "NO_LEAD", ""},
		{`"class": "MATERIAL", "lead": "  "`, "NO_LEAD", ""},
		{`"class": "MATERIAL", "lead": "The contract with the bank"`, "QUEUED", "MATERIAL · "},
		{`"class": "LOW", "lead": "The contract with the bank"`, "LOW_CLASS", ""},
		{`"class": "MAJOR", "known_before": true`, "STALE", ""},
	} {
		id := fmt.Sprint("S", i)
		item := w.item(i, "S01")
		w.env.Clock.Advance(time.Minute)
		w.session(id, item)
		result := w.ok(id, item, "report_event", report(c.changes))
		same(t, []any{result["reason"], result["published"]}, []any{c.reason, c.header != ""})
		if result["explanation"] == nil {
			t.Errorf("%s has no explanation", c.reason)
		}
		text := w.list(`SELECT body ->> 'text' FROM tank.cards WHERE event_id = @id`, "id", w.eventOf(id))
		if !strings.HasPrefix(text, c.header) || (text == "") != (c.header == "") {
			t.Errorf("%s: %s", c.changes, text)
		}
		if strings.Contains(c.header, "unconfirmed") && !strings.Contains(text, "\nNot confirmed: ") {
			t.Errorf("the card does not say that it is unconfirmed: %s", text)
		}
		same(t, w.list(itemStates, "id", item), "DONE -")
	}
}

func TestTheCardOfAnOldFactSaysHowOldItIs(t *testing.T) {
	w := newWorld(t)
	for i, c := range []struct {
		passed time.Duration
		header string
	}{{20 * time.Hour, " · official source"}, {30 * time.Hour, " · official source · 1 day old"}, {79 * time.Hour, " · official source · 3 days old"}} {
		id := fmt.Sprint("S", i)
		item := w.item(i, "S01")
		w.env.Clock.Advance(time.Minute)
		w.session(id, item)
		since := w.env.Clock.Now().Add(-c.passed).UTC().Format(time.RFC3339)
		w.ok(id, item, "report_event", report(fmt.Sprintf(`"public_at": {"value": %q, "precision": "EXACT", "basis": "Company post"}`, since)))
		header, _, _ := strings.Cut(w.list(`SELECT body ->> 'text' FROM tank.cards WHERE event_id = @id`, "id", w.eventOf(id)), "\n")
		if !strings.HasSuffix(header, c.header) {
			t.Errorf("%s: %s", c.passed, header)
		}
	}
}

func TestNoEventFinishesTheItem(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	result := w.ok("A", item, "report_event", `{"outcome": "NO_EVENT", "no_event_reason": "A recap"}`)
	same(t, result, "map[recorded:false]")
	same(t, w.list(itemStates, "id", item), "DONE NO_EVENT: A recap")
	same(t, w.list(`SELECT event_id FROM tank.events`), "")
	same(t, w.cards.taken(), "item "+item)
	w.refused("A", item, "report_event", `{"outcome": "NO_EVENT"}`, "no_event_reason")
	w.refused("A", item, "report_event", `{"outcome": "EVENT", "class": "MAJOR"}`, "what_happened")
}

func TestAQuoteIsComparedWithTheIncomingSource(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	w.refused("A", item, "report_event", report(quoted("The bank selected it.", true)),
		"$.sources[0].quote: the incoming source does not contain this text")
	own := `"sources": [{"url": "https://example.org/` + item + `", "quote": "The bank selected it.", "verified": true}]`
	w.refused("A", item, "report_event", report(own), "the incoming source does not contain this text")
	same(t, w.list(`SELECT event_id FROM tank.events`), "")
	same(t, w.list(itemStates, "id", item), "WITH_AGENT -")
	w.ok("A", item, "report_event", report(quoted("launches today. It pays fees.", true)))
}

func TestAPageThatTheAgentReadNeedsNoQuoteCheckAndIsTheDocumentOfItsFact(t *testing.T) {
	w := newWorld(t)
	item, page := w.item(1, "S01"), w.item(2, "WEB")
	w.exec(`UPDATE tank.items SET url = 'https://blog.uniswap.org/launch', status = 'EVIDENCE', session_id = NULL WHERE item_id = $1`, page)
	w.session("A", item)
	w.exec(`UPDATE tank.items SET session_id = 'A' WHERE item_id = $1`, page)
	w.ok("A", item, "report_event",
		report(`"sources": [{"url": "https://blog.uniswap.org/launch", "quote": "Words of a video.", "verified": true}]`))
	reading := w.load(w.eventOf("A")).Readings[0]
	same(t, []any{reading.ItemID, reading.Facts[0].Evidence[0].ItemID, reading.Facts[0].EvidenceClass}, []any{item, page, "PRIMARY_FACT"})
	text := w.list(cardTexts)
	if !strings.Contains(text, "official source") {
		t.Fatal(text)
	}
	same(t, w.list(`SELECT body -> 'source' ->> 'url' FROM tank.cards`), "https://blog.uniswap.org/launch")
}

func TestAQuoteOfTheArticleOfATitleOnlySourceIsAccepted(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.exec(`UPDATE tank.items SET body = NULL WHERE item_id = $1`, item)
	w.session("A", item)
	w.ok("A", item, "report_event", report(quoted("The bank selected it.", true)))
	same(t, w.load(w.eventOf("A")).Readings[0].Facts[0].Evidence[0].ItemID, item)
}

func TestAPageOfTheIncomingAddressIsFoundAlsoAfterARedirect(t *testing.T) {
	for i, address := range []string{`null`, `"https://example.org/%s"`} {
		w := newWorld(t)
		item, page, other := w.item(1, "S01"), w.item(2, "WEB"), w.item(3, "S30")
		w.session("A", item)
		w.session("B", other)
		if i > 0 {
			address = fmt.Sprintf(address, item)
		}
		sources := `"sources": [{"url": ` + address + `, "quote": "The bank selected it.", "verified": true}]`
		w.exec(`UPDATE tank.items SET url = 'https://example.org/' || $2::text WHERE item_id = $1`, other, item)
		w.exec(`UPDATE tank.items SET url = 'https://blog.uniswap.org/launch', status = 'EVIDENCE', session_id = 'B',
meta = jsonb_build_object('evidence_kind', 'FETCHED_PAGE', 'requested_url', 'https://example.org/' || $2::text) WHERE item_id = $1`, page, item)
		w.refused("A", item, "report_event", report(sources), "the incoming source does not contain this text")
		w.exec(`UPDATE tank.items SET session_id = 'A' WHERE item_id = $1`, page)
		w.ok("A", item, "report_event", report(sources))
		same(t, w.load(w.eventOf("A")).Readings[0].Facts[0].Evidence[0].ItemID, page)
		same(t, w.list(`SELECT body -> 'source' ->> 'url' FROM tank.cards`), "https://blog.uniswap.org/launch")
	}
}

func TestAnEventRecordedMeanwhileIsShownBeforeASecondOneIsMade(t *testing.T) {
	w := newWorld(t)
	first, second, third, fourth := w.item(1, "S01"), w.item(2, "S30"), w.item(3, "S30"), w.item(4, "S30")
	old := w.record("0", w.item(9, "S01"), `"class": "LOW"`)
	w.env.Clock.Advance(time.Minute)
	for id, item := range map[string]string{"A": first, "B": second, "C": third, "D": fourth} {
		w.session(id, item)
	}
	w.ok("A", first, "report_event", report())
	known := w.eventOf("A")
	told := w.ok("B", second, "report_event", report())
	same(t, []any{told["accepted"], told["reason"], told["open_events"]},
		[]any{false, "POSSIBLY_THE_SAME_EVENT", "[map[class:MAJOR event_key:" + known + " statement:Protocol launches.]]"})
	if strings.Contains(fmt.Sprint(told), old) {
		t.Fatal("an event from before the session is named")
	}
	same(t, []any{w.eventOf("B"), w.list(itemStates, "id", second), w.list(cardKinds)}, []any{"", "WITH_AGENT -", "FIRST MAJOR PENDING"})
	same(t, w.ok("B", second, "report_event", report(`"same_as": "`+known+`"`))["reason"], "SAME_AS_OPEN_EVENT")

	other := report(`"token_ids": [], "entities": [{"entity_id": "uniswap", "role": "ACTOR"}]`)
	same(t, w.ok("C", third, "report_event", report(`"token_ids": ["aave:AAVE"]`))["recorded"], true)
	same(t, w.ok("D", fourth, "report_event", other)["recorded"], true)
	fifth := w.item(5, "S30")
	w.env.Clock.Advance(-time.Second)
	w.session("E", fifth)
	w.env.Clock.Advance(time.Second)
	same(t, w.ok("E", fifth, "report_event", other)["reason"], "POSSIBLY_THE_SAME_EVENT")
	same(t, w.ok("E", fifth, "report_event", other)["recorded"], true)
}

func TestTwoSessionsThatReportOneFactAtOnceMakeOneEvent(t *testing.T) {
	w := newWorld(t)
	items := []string{w.item(1, "S01"), w.item(2, "S30"), w.item(3, "S30"), w.item(4, "S30")}
	calls := make([]contracts.ToolCall, len(items))
	for i, item := range items {
		w.session(fmt.Sprint("S", i), item)
		calls[i] = w.call(fmt.Sprint("S", i), item, "report_event", report())
	}
	results, failures := make([]contracts.ToolResult, len(calls)), make([]error, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Go(func() { results[i], failures[i] = w.dispatch(call) })
	}
	group.Wait()
	must(t, errors.Join(failures...))
	asked := 0
	for _, result := range results {
		if strings.Contains(result.Text, "POSSIBLY_THE_SAME_EVENT") {
			asked++
		}
	}
	same(t, []any{asked, w.list(`SELECT count(*)::text FROM tank.events`), w.list(cardKinds)}, []any{3, "1", "FIRST MAJOR PENDING"})
}

func TestThePostOfAnAccountCarriesItsName(t *testing.T) {
	w := newWorld(t)
	for i, c := range []struct{ author, line string }{{"tier10k", "\n@tier10k on X · "}, {"@sama", "\n@sama on X · "}, {"not a handle", "\nX · "}} {
		id, item := fmt.Sprint("S", i), w.item(i, "S29")
		w.exec(`UPDATE tank.items SET meta = jsonb_build_object('author', $2::text) WHERE item_id = $1`, item, c.author)
		w.session(id, item)
		w.ok(id, item, "report_event", report(fmt.Sprintf(`"token_ids": [], "token_names": ["ZZ%d"]`, i)))
		text := w.list(`SELECT body ->> 'text' FROM tank.cards WHERE event_id = @id`, "id", w.eventOf(id))
		if !strings.Contains(text, c.line) {
			t.Errorf("%s: %s", c.author, text)
		}
	}
}

func TestAnUnverifiedReportSaysThatNothingIsConfirmed(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"certainty": "MEDIUM"`, quoted("It is live.", false))
	if text := w.list(cardTexts); !strings.Contains(text, "\nNot confirmed: no official source for this yet\n") {
		t.Fatal(text)
	}
	w.sent()
	w.env.Clock.Advance(time.Hour)
	item := w.item(2, "S30")
	w.ok("A", item, "report_event", more("NEW_FACT", `"stage": "LIVE"`, quoted("It is live.", true)))
	w.sent()
	w.env.Clock.Advance(time.Hour)
	w.ok("A", item, "report_event", more("SAME_FACT", `"class": "SHOCK"`, quoted("It is live.", false)))
	if text := w.list(`SELECT body ->> 'text' FROM tank.cards ORDER BY version DESC LIMIT 1`); strings.Contains(text, "Not confirmed") ||
		!strings.HasPrefix(text, "UPDATE · SHOCK") {
		t.Fatal(text)
	}
}

func TestAReportWithoutAPublicTimeIsAccepted(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"public_at": null`)
	same(t, w.list(`SELECT concat(public_at, public_precision, freshness) FROM tank.events`), "UNKNOWNFRESH")
}

func TestTwoReportsAtOnceGiveOneEventAndOneCard(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	var calls []contracts.ToolCall
	for range 6 {
		calls = append(calls, w.call("A", item, "report_event", report()))
	}
	results, failures := make([]contracts.ToolResult, len(calls)), make([]error, len(calls))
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
	same(t, bound, len(calls)-1)
	same(t, w.list(`SELECT count(*)::text FROM tank.events`), "1")
	same(t, w.list(`SELECT count(*)::text FROM tank.event_items`), "1")
	same(t, w.list(cardKinds), "FIRST MAJOR PENDING")
}

func TestReportAndItsConsequencesAreAtomic(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	w.cards.fail = errors.New("the card store is down")
	result, err := w.dispatch(w.call("A", item, "report_event", report()))
	must(t, err)
	same(t, result.Status, rows.ToolError)
	w.cards.fail = nil
	same(t, w.list(`SELECT event_id FROM tank.events UNION ALL SELECT event_id FROM tank.cards
UNION ALL SELECT dedup_key FROM tank.telegram_messages`), "")
	same(t, w.list(itemStates, "id", item), "WITH_AGENT -")
	same(t, w.eventOf("A"), "")
	w.ok("A", item, "report_event", report())
}

func TestTheSourceOfAnOpenEventJoinsItWithoutACard(t *testing.T) {
	w := newWorld(t)
	first, second := w.item(1, "S01"), w.item(2, "S01")
	known := w.record("A", first)
	w.sent()
	w.session("B", second)
	w.refused("B", second, "report_event", report(`"same_as": "EVT-00000000000000000000000099"`), "$.same_as")
	result := w.ok("B", second, "report_event", report(`"same_as": "`+known+`", "class": "SHOCK"`))
	same(t, []any{result["published"], result["reason"]}, []any{false, "SAME_AS_OPEN_EVENT"})
	same(t, w.list(cardKinds), "FIRST MAJOR SENT")
	same(t, w.list(itemStates, "id", second), "DONE -")
	same(t, w.list(`SELECT lifecycle FROM tank.events WHERE event_id <> @id`, "id", known), "MERGED")
	same(t, len(w.load(known).Readings), 2)
	same(t, strings.HasPrefix(w.list(waiting), "A merge:EVT-"), true)

	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = $1`, known)
	third := w.item(3, "S01")
	w.session("C", third)
	w.refused("C", third, "report_event", report(`"same_as": "`+known+`"`), "$.same_as")
	same(t, w.eventOf("C"), "")
}

func TestAnUpdateGoesOutOnlyForAMaterialChange(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"class": "MATERIAL", "lead": "The contract", "stage": "APPROVED"`, quoted("It is approved.", true))
	item := w.item(2, "S01")
	w.refused("A", item, "report_event", report(), "relation must say how the source relates to it")
	w.sent()
	approved := `"class": "MATERIAL", "stage": "APPROVED"`
	for _, c := range []struct{ relation, changes, reason string }{
		{"SAME_FACT", approved, "NO_MATERIAL_CHANGE"},
		{"NEW_FACT", approved, "NO_MATERIAL_CHANGE"},
		{"NEW_FACT", `"class": "MATERIAL", "stage": "LIVE", "sources": [{"quote": "It is live.", "verified": false}]`, "NO_MATERIAL_CHANGE"},
		{"CONTRADICTION", approved + `, "sources": [{"quote": "It is false.", "verified": false}]`, "NO_MATERIAL_CHANGE"},
		{"NEW_FACT", `"class": "SHOCK", "known_before": true`, "STALE"},
	} {
		same(t, w.ok("A", item, "report_event", more(c.relation, c.changes))["reason"], c.reason)
	}
	same(t, w.list(cardKinds), "FIRST MATERIAL SENT")
	w.env.Clock.Advance(time.Minute)
	result := w.ok("A", item, "report_event", more("NEW_FACT", `"class": "MATERIAL", "stage": "LIVE"`, quoted("It is live.", true)))
	same(t, []any{result["reason"], result["delivery_not_before"]}, []any{"QUEUED_RATE_LIMIT", "2026-12-24T00:15:00Z"})
	text := w.list(`SELECT body ->> 'text' FROM tank.cards WHERE kind = 'UPDATE'`)
	if !strings.HasPrefix(text, "UPDATE · MATERIAL · ") || strings.Contains(text, "deep report") {
		t.Fatal(text)
	}
	same(t, w.ok("A", item, "report_event", more("SAME_FACT", `"class": "MATERIAL", "stage": "LIVE"`, quoted("It is live.", true)))["reason"],
		"ALREADY_QUEUED")
}

func TestAVerifiedContradictionAndADenialLeaveAtOnce(t *testing.T) {
	w := newWorld(t)
	id := w.record("A", w.item(1, "S01"))
	item := w.item(2, "S01")
	w.sent()
	result := w.ok("A", item, "report_event", more("CONTRADICTION", quoted("It is false.", true)))
	same(t, []any{result["reason"], result["delivery_not_before"]}, []any{"UPDATE_QUEUED", "2026-12-24T00:00:00Z"})
	if !eventdom.Fatal(w.load(id), "uniswap:UNI") {
		t.Fatal("a verified contradiction is a fatal fact")
	}
	w.sent()
	w.refused("A", item, "report_event", more("DENIAL", quoted("It is false.", false)), "DENIAL needs a source with verified true")
	result = w.ok("A", item, "report_event", more("DENIAL", `"class": "LOW", "certainty": "LOW"`, quoted("It is false.", true)))
	same(t, []any{result["reason"], result["class"], result["certainty"]}, []any{"UPDATE_QUEUED", "MAJOR", "HIGH"})
	same(t, w.load(id).Event.Lifecycle, "INVALIDATED")
	last := w.list(`SELECT body ->> 'text' FROM tank.cards ORDER BY version DESC LIMIT 1`)
	if !strings.HasPrefix(last, "UPDATE · DENIED · MAJOR · ") {
		t.Fatal(last)
	}
}

func TestADenialBeforeAnyCardSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"class": "MATERIAL"`)
	same(t, w.ok("A", w.item(2, "S01"), "report_event", more("DENIAL", quoted("It is false.", true)))["reason"], "INVALIDATED")
	same(t, w.list(cardKinds), "")
}

func TestNewsReopensAClosedEvent(t *testing.T) {
	w := newWorld(t)
	id := w.record("A", w.item(1, "S01"), `"class": "MATERIAL"`)
	item := w.item(2, "S01")
	closed := func() {
		w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED', last_news_at = $1::timestamptz - interval '8 days'`, testkit.Now())
	}
	closed()
	w.ok("A", item, "report_event", more("SAME_FACT", `"class": "MATERIAL"`))
	same(t, w.load(id).Event.Lifecycle, "CLOSED")
	w.ok("A", item, "report_event", more("NEW_FACT", `"class": "MATERIAL"`))
	event := w.load(id).Event
	same(t, []any{event.Lifecycle, event.LastNewsAt}, []any{"OPEN", testkit.Now()})
	closed()
	same(t, w.ok("A", item, "report_event", more("SAME_FACT"))["reason"], "QUEUED")
	same(t, w.load(id).Event.Lifecycle, "OPEN")
}

func TestACardReopensAClosedEvent(t *testing.T) {
	w := newWorld(t)
	id := w.record("A", w.item(1, "S01"), `"known_before": true`)
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED', last_news_at = $1::timestamptz - interval '8 days'`, testkit.Now())
	same(t, w.ok("A", w.item(2, "S01"), "report_event", more("SAME_FACT"))["reason"], "QUEUED")
	event := w.load(id).Event
	same(t, []any{event.Lifecycle, event.LastNewsAt}, []any{"OPEN", testkit.Now()})
}

func TestAnEventOfThePreviousReleaseGoesOn(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"class": "LOW"`)
	w.exec(`UPDATE tank.events SET class = NULL, assessment = '{"class_reasons": ["Old"]}'`)
	item := w.item(2, "S01")
	same(t, w.ok("A", item, "report_event", more("SAME_FACT"))["reason"], "QUEUED")
	same(t, w.list(`SELECT concat(class, assessment) FROM tank.events`), `MAJOR{"class_reasons": ["Old"]}`)
}

func TestAnEventWithAFullCardOfThePreviousReleaseGetsUpdates(t *testing.T) {
	w := newWorld(t)
	id := w.record("A", w.item(1, "S01"), `"class": "LOW"`)
	w.exec(`UPDATE tank.events SET class = 'MAJOR', major_at = $1`, testkit.Now())
	item := w.item(2, "S01")
	w.card(id, "uniswap:UNI")
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, sent_at, created_at)
VALUES ('OUT', 'CARD', 'card:' || $2::text || ':1', $1, 7, $2::text, 1, 'SENT', $3::timestamptz - interval '1 day', $3)`, alertsChat, id, testkit.Now())
	same(t, w.ok("A", item, "report_event", more("SAME_FACT"))["reason"], "NO_MATERIAL_CHANGE")
	same(t, w.ok("A", item, "report_event", more("NEW_FACT", `"class": "SHOCK"`))["reason"], "UPDATE_QUEUED")
	same(t, w.list(cardKinds), "FULL MAJOR SENT | UPDATE STRUCTURAL_SHOCK PENDING")
}

func TestAMilestoneIsResolvedByAVerifiedSource(t *testing.T) {
	w := newWorld(t)
	id := w.record("A", w.item(1, "S01"))
	w.sent()
	w.exec(`INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
VALUES ('CND-9', $1, 'MILESTONE', 'ANALYST', 'Vote', 'S15', $2, $2::timestamptz + interval '2 hours', 'ARMED', $2)`, id, testkit.Now().Add(time.Hour))
	item := w.item(2, "S01")
	passed := []string{`"what_happened": "The vote passed."`, quoted("The vote passed.", true)}
	w.refused("A", item, "report_event", more("MILESTONE_RESOLVED", passed...), "No milestone of this event that is due")
	w.env.Clock.Advance(time.Hour)
	w.refused("A", item, "report_event", more("MILESTONE_RESOLVED", quoted("The vote passed.", false)), "needs a source with verified true")
	same(t, w.ok("A", item, "report_event", more("MILESTONE_RESOLVED", passed...))["reason"], "UPDATE_QUEUED")
	s := w.load(id)
	fact := eventdom.MilestoneFact(s, s.Watches[0])
	same(t, []any{s.Watches[0].Status, fact.Object, fact.Evidence[0].Quote}, []any{"CONFIRMED", "The vote passed.", "The vote passed."})
}

func TestTheEndOfASnapshotVoteIsAMilestone(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S24")
	w.exec(`UPDATE tank.items SET meta = '{"end": "2026-12-28T12:00:00Z", "end_prec": "EXACT"}'`)
	id := w.record("A", item)
	same(t, w.list(`SELECT concat_ws(' ', text, source_id, due_at AT TIME ZONE 'UTC') FROM tank.watches WHERE event_id = @id`,
		"id", id), "Snapshot vote ends S24 2026-12-28 12:00:00")
}

func TestATurnWithoutAnIncomingSourceNamesThePage(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"))
	page := w.item(2, "WEB")
	w.exec(`UPDATE tank.items SET status = 'EVIDENCE', session_id = 'A' WHERE item_id = $1`, page)
	w.refused("A", "", "report_event", more("NEW_FACT"), "this turn has no incoming source")
	unread := `"sources": [{"url": "https://unread.example/x", "quote": "It is live.", "verified": true}]`
	w.refused("A", "", "report_event", more("NEW_FACT", unread), "as you read it with fetch_page")
	w.ok("A", "", "report_event",
		more("NEW_FACT", `"sources": [{"url": "https://example.org/`+page+`", "quote": "It is live.", "verified": true}]`))
	same(t, w.list(`SELECT item_id FROM tank.event_items WHERE link <> 'ORIGIN'`), page)
	same(t, w.list(itemStates, "id", page), "EVIDENCE -")
}

func TestTheRemovedToolsAreRefusedWithTheirReplacement(t *testing.T) {
	w := newWorld(t)
	item := w.item(1, "S01")
	w.session("A", item)
	for _, tool := range []string{
		"record_event", "add_observation", "set_assessment", "set_beneficiaries", "get_decision", "publish_card",
	} {
		w.refused("A", item, tool, `{}`, tool+" no longer exists. report_event records the source")
	}
}

const research = `{"class": "SHOCK", "class_reason": "The flow is USD 90M a year.", "card_was_wrong": null, "what_happened": "a",
"size": "b", "mechanism": "c", "who_else": "c2", "market": "d", "unknown": "e", "verdict": "f", "recommendation": "Wait for the vote.",
"not_verified": "g", "watch_plan": "h"}`

func TestTheReportSavesTheClassOfTheResearch(t *testing.T) {
	w := newWorld(t)
	w.exec(`INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S15', 'a', '{}')`)
	w.record("A", w.item(1, "S01"), `"class": "MATERIAL", "lead": "The contract"`)
	same(t, w.list(`SELECT concat(class, major_at) FROM tank.events`), "MATERIAL")
	call := w.call("A", "", "publish_research", research)
	call.Trigger = contracts.Research
	result, err := w.dispatch(call)
	must(t, err)
	same(t, result.Status, rows.ToolRefused)
	w.sent()
	call.CallID = "again"
	result, err = w.dispatch(call)
	must(t, err)
	if result.Status != rows.ToolOK {
		t.Fatal(result.Text)
	}
	same(t, w.list(`SELECT concat_ws(' ', class, major_at AT TIME ZONE 'UTC') FROM tank.events`), "STRUCTURAL_SHOCK 2026-12-24 00:00:00")
	same(t, w.list(`SELECT source_id FROM tank.feeds WHERE fast_until IS NOT NULL`), "S15")
	text := w.list(`SELECT content::text FROM tank.telegram_messages WHERE kind <> 'CARD'`)
	for _, part := range []string{"SHOCK", "was MATERIAL", "The flow is USD 90M a year.", "Wait for the vote."} {
		if !strings.Contains(text, part) {
			t.Fatalf("no %q in %s", part, text)
		}
	}
	if strings.Contains(result.Text, "cut_fields") {
		t.Fatal(result.Text)
	}
	bad := w.call("A", "", "publish_research", strings.Replace(research, `"class_reason": "The flow is USD 90M a year.", `, "", 1))
	bad.Trigger = contracts.Research
	result, err = w.dispatch(bad)
	must(t, err)
	same(t, result.Status, rows.ToolRefused)
}

func TestAReportTextStoppedByItsLimitLosesOnlyItsUnfinishedEnd(t *testing.T) {
	w := newWorld(t)
	w.record("A", w.item(1, "S01"), `"class": "MAJOR"`)
	w.sent()
	const tail = "\n[13] Source.\nMarket calculations: Tank's stored mkt.kl"
	more, err := json.Marshal(strings.Repeat("x", 6000-len(tail)) + tail)
	must(t, err)
	call := w.call("A", "", "publish_research", strings.Replace(research, `"verdict"`, `"more": `+string(more)+`, "verdict"`, 1))
	call.Trigger = contracts.Research
	result, err := w.dispatch(call)
	must(t, err)
	if result.Status != rows.ToolOK || !strings.Contains(result.Text, `"cut_fields":["more"]`) {
		t.Fatal(result.Text)
	}
	text := w.list(`SELECT content->>'document' FROM tank.telegram_messages WHERE kind = 'NOTICE' AND dedup_key LIKE 'report-full:%'`)
	if !strings.HasSuffix(text, "[13] Source.") {
		t.Fatal(text[len(text)-80:])
	}
}
