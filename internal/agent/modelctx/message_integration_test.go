//go:build integration

package modelctx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const turnSeq = 10

func recordedReason(call any) (tool, status, reason string) {
	parts, _ := call.([]any)
	return record.PyStr(parts[0]), record.PyStr(parts[1]), record.Str(record.Record{"reason": parts[2]}, "reason")
}

func recordedMessage(t *testing.T, c golden.Case) (any, error) {
	t.Helper()
	w := newWorld(t)
	var raw []json.RawMessage
	must(t, json.Unmarshal(c.Args, &raw))
	var given []givenItem
	must(t, json.Unmarshal(raw[1], &given))
	w.addItems(given...)
	payload, err := record.DecodeRecord(raw[0])
	must(t, err)
	if c.Fn == "reminder" {
		calls, err := record.Decode(raw[2])
		must(t, err)
		list, _ := calls.([]any)
		for i, call := range list {
			tool, status, reason := recordedReason(call)
			content, err := json.Marshal(rows.ToolResultContent{Text: "{}", Reason: reason})
			must(t, err)
			w.result(turnSeq+1+i, tool, status, string(content))
		}
		payload["turn_seq"] = turnSeq
		return w.message(contracts.CompletionReminder, payload)
	}
	var x *extraction
	must(t, json.Unmarshal(raw[2], &x))
	if x != nil {
		w.addEvent(*x, given[0].Stored.ObservedAt)
	}
	return w.message(contracts.InputKind(record.Str(payload, "kind")), payload)
}

func TestParity_message(t *testing.T) {
	for _, file := range []string{"testdata/golden/messages.jsonl.gz", "testdata/golden/reminders.jsonl.gz"} {
		for _, c := range golden.Load(t, file) {
			t.Run(c.Name, func(t *testing.T) {
				got, err := recordedMessage(t, c)
				must(t, err)
				var want string
				must(t, json.Unmarshal(c.Out, &want))
				text, _ := got.(string)
				if text == want {
					return
				}
				shown, err := record.DecodeRecord([]byte(text))
				must(t, err)
				if expired := strings.Contains(want, `"call_expired":true`); expired || c.Fn == "reminder" {
					recorded, err := record.DecodeRecord([]byte(want))
					must(t, err)
					if expired {
						delete(record.Map(recorded, "current_event"), "call_expired")
					} else {
						delete(shown, "reminder")
						delete(recorded, "reminder")
					}
					want, err = record.Canonical(recorded)
					must(t, err)
					if text, err = record.Canonical(shown); err != nil || text == want {
						return
					}
				}
				if differences := golden.Diff([]byte(want), shown, golden.CompareOptions{}); differences != "" {
					t.Fatal(differences)
				}
				t.Fatalf("got  %s\nwant %s", text, want)
			})
		}
	}
}

func article(body string) givenItem {
	var one givenItem
	title, url := "Exchange lists a token", "https://example.test/listing"
	one.Source.SourceID = "S01"
	one.Stored.Title, one.Stored.Body, one.Stored.URL = &title, &body, &url
	one.Stored.ObservedAt = testkit.Now()
	one.Stored.Meta = json.RawMessage(`{}`)
	return one
}

func reminderOf(item string) record.Record {
	return record.Record{
		"kind": "COMPLETION_REMINDER", "session_id": sessionID, "item_id": item, "reminded_kind": "NEW_ITEM",
		"attempt": 1, "reminder": 1, "reminder_limit": 20, "turn_seq": turnSeq,
	}
}

func TestPort_missing_outcome_reminds_same_session_with_format_and_refusals(t *testing.T) {
	w := newWorld(t)
	w.addItems(article(strings.Repeat("Full article body that is already in the session. ", 200)))
	w.input(turnSeq, "item:"+itemOne)
	w.result(turnSeq+1, "report_event", "REFUSED", `{"text": "", "reason": "$.class: required field missing"}`)
	text, err := w.message(contracts.CompletionReminder, reminderOf(itemOne))
	must(t, err)
	if len(text) >= 6000 || strings.Contains(text, "Full article body") {
		t.Errorf("the reminder repeats the source: %d bytes", len(text))
	}
	content, err := record.DecodeRecord([]byte(text))
	must(t, err)
	if len(content) != 3 || record.Map(content, "message")["item_id"] != nil {
		t.Errorf("content is %v", content)
	}
	source := record.Record{
		"title": "Exchange lists a token", "source": "SEC · S01", "url": "https://example.test/listing",
		"observed_at": "2026-12-24T00:00:00Z",
	}
	if !record.Equal(content["source"], source) {
		t.Errorf("source is %v", content["source"])
	}
	if reminder := record.Str(content, "reminder"); !strings.Contains(reminder, "- report_event: $.class: required field missing") {
		t.Error(reminder)
	}
}

func TestAReminderListsOnlyTankRefusalsOfItsTurn(t *testing.T) {
	w := newWorld(t)
	w.result(turnSeq-1, "get_item", "REFUSED", `{"text": "", "reason": "an earlier turn"}`)
	w.input(turnSeq, "item:1")
	w.result(turnSeq+1, "get_item", "REFUSED", `{"text": "\u0000", "reason": "first\u0000"}`)
	w.result(turnSeq+2, "bash", "ERROR", `{"text": "", "reason": "a tool of the sandbox"}`)
	w.result(turnSeq+3, "get_event", "OK", `{"text": "{}"}`)
	w.result(turnSeq+4, "web_search", "ERROR", `{"text": "failed"}`)
	w.input(turnSeq+5, "item:2")
	w.result(turnSeq+6, "get_item", "REFUSED", `{"text": "", "reason": "a later turn"}`)
	lines, err := w.context.refusals(testkit.Context(t), w.store, sessionID, record.Record{"turn_seq": int64(turnSeq)})
	must(t, err)
	if got := strings.Join(lines, "|"); got != "- get_item: first\x00|- web_search: ERROR" {
		t.Errorf("refusals are %q", got)
	}
	if lines, err = w.context.refusals(testkit.Context(t), w.store, sessionID, record.Record{}); err != nil || lines != nil {
		t.Errorf("without a turn: %v, %v", lines, err)
	}
}

func TestPort_initial_message_is_text_and_the_incoming_item_stays_implicit(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("The whole text"))
	text, err := w.message(contracts.NewItem, record.Record{"kind": "NEW_ITEM", "item_id": itemOne})
	must(t, err)
	content, err := record.DecodeRecord([]byte(text))
	must(t, err)
	item := record.Map(content, "item")
	if item["text"] != "The whole text" || item["observed_at"] != "2026-12-24T00:00:00Z" || strings.Contains(text, itemOne) {
		t.Errorf("message is %s", text)
	}
	if _, shown := content["current_event"]; shown {
		t.Error("a session without an event shows one")
	}
}

func TestAMergeShowsEveryMovedItem(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("one"), article("two"))
	second := strings.TrimSuffix(itemOne, "1") + "2"
	for _, c := range []struct {
		ids  []any
		want string
	}{
		{[]any{second, itemOne}, "two one"},
		{[]any{second, "ITM-00000000000000000000000009"}, "two"},
		{[]any{}, ""},
	} {
		content := w.shown(contracts.ItemAdded, record.Record{
			"kind": "ITEM_ADDED", "event_id": eventID, "absorbed_event_id": eventID, "item_ids": c.ids, "reading_ids": []any{},
		})
		var texts []string
		if one := record.Map(content, "item"); one != nil {
			texts = append(texts, record.Str(one, "text"))
		}
		for _, one := range record.List(content, "items") {
			item, _ := one.(record.Record)
			texts = append(texts, record.Str(item, "text"))
		}
		if got := strings.Join(texts, " "); got != c.want {
			t.Errorf("%v shows %q, want %q", c.ids, got, c.want)
		}
	}
}

func TestTheEventShowsWhatNoCardHasTold(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("Body"))
	due := testkit.Now()
	x := extraction{Statement: "S", Certainty: "HIGH", Freshness: "FRESH", Claims: []rows.Fact{
		{Type: "FACT", Quote: "ordinary", Directionality: "NONE", EvidenceClass: "PRIMARY_FACT", Verified: true},
	}}
	w.addEvent(x, testkit.Now())
	view, err := w.context.Event(testkit.Context(t), w.store, eventID)
	must(t, err)
	if view["milestone_resolved"] == true || len(record.List(view, "claims")) != 1 {
		t.Fatalf("event is %v", view)
	}
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: watchID, EventID: eventID, Kind: rows.WatchMilestone, Origin: "ANALYST", Text: "Vote ends",
			SourceID: new(string), DueAt: &due, Status: rows.WatchConfirmed, ExpiresAt: due.Add(time.Hour), CreatedAt: due,
		})
	})
	view, err = w.context.Event(testkit.Context(t), w.store, eventID)
	must(t, err)
	if view["milestone_resolved"] != true {
		t.Errorf("the confirmed milestone is not shown: %v", view)
	}
}

func TestAMilestoneOutcomeIsAResolutionAndNotAClaim(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("Body"), article("Result"))
	source := "S01"
	due := testkit.Now()
	w.addEvent(extraction{Statement: "S", Certainty: "HIGH", Freshness: "FRESH"}, due)
	watch := rows.Watch{
		WatchID: watchID, EventID: eventID, Kind: rows.WatchMilestone, Origin: "ANALYST", Text: "Vote ends",
		SourceID: &source, DueAt: &due, Status: rows.WatchConfirmed, ExpiresAt: due.Add(time.Hour), CreatedAt: due,
	}
	second := strings.TrimSuffix(itemOne, "1") + "2"
	official := rows.Fact{
		ID: "OBS-00000000000000000000000002.1", Type: "FACT", Quote: "The vote passed.", Subject: "Vote",
		Predicate: "passed", Object: "today", Directionality: "NONE", EvidenceClass: "PRIMARY_FACT", Verified: true,
		Evidence: []rows.Citation{{ItemID: second, Quote: "The vote passed."}},
	}
	outcome := eventdom.NewMilestoneFact(watch, "Passed", official.Evidence)
	outcome.ID = "OBS-00000000000000000000000002.2"
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.AddWatch(ctx, tx, watch); err != nil {
			return err
		}
		return eventsdb.AddReading(ctx, tx, rows.Reading{
			ReadingID: "OBS-00000000000000000000000002", EventID: eventID, ItemID: second, Link: rows.LinkCorroboration,
			Facts: []rows.Fact{official, outcome}, CreatedAt: due.Add(time.Minute),
		})
	})
	event := record.Map(w.shown(contracts.Milestone, record.Record{"kind": "MILESTONE", "event_id": eventID}), "current_event")
	claims, resolutions := record.List(event, "claims"), record.List(event, "milestone_resolutions")
	if len(claims) != 1 || len(resolutions) != 1 || event["next_milestone"] != nil {
		t.Fatalf("event is %v", event)
	}
	claim, _ := claims[0].(record.Record)
	resolution, _ := resolutions[0].(record.Record)
	proofs := record.List(resolution, "evidence")
	if claim["quote"] != official.Quote || resolution["outcome"] != "Passed" || len(proofs) != 1 ||
		record.Str(proofs[0].(record.Record), "quote") != official.Quote {
		t.Errorf("claim %v, resolution %v", claim, resolution)
	}
}

func TestAnUnknownEventOrItemIsNotShown(t *testing.T) {
	w := newWorld(t)
	event, err := w.context.Event(testkit.Context(t), w.store, eventID)
	if err != nil || event != nil {
		t.Errorf("event: %v, %v", event, err)
	}
	content := w.shown(contracts.NewItem, record.Record{"kind": "NEW_ITEM", "item_id": itemOne})
	if item, present := content["item"]; !present || item != nil {
		t.Errorf("content is %v", content)
	}
}

func TestAQuestionIsNotWrittenHere(t *testing.T) {
	_, err := newWorld(t).message(contracts.UserQuestion, record.Record{"kind": "USER_QUESTION"})
	if err == nil || err.Error() != "An input of kind USER_QUESTION has no text of this kind" {
		t.Errorf("error is %v", err)
	}
}

func turnTimes(t *testing.T, content, want record.Record) {
	t.Helper()
	if got := fmt.Sprint(content["turn"]); got != fmt.Sprint(want) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAResearchMessageCarriesTheTaskAndTheEvent(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("Body"))
	w.addEvent(extraction{Statement: "S", Certainty: "HIGH", Freshness: "FRESH"}, testkit.Now())
	research := record.Record{
		"kind": "RESEARCH", "event_id": eventID, "card_kind": "FULL", "card_sent_at": "2026-12-24T00:00:00Z",
	}
	if _, err := w.message(contracts.Research, research); err == nil || !strings.Contains(err.Error(), "has no turn") {
		t.Fatalf("a research message outside a turn: %v", err)
	}
	started := testkit.Now().Add(47 * time.Minute)
	w.session.TurnStartedAt = &started
	content := w.shown(contracts.Research, research)
	message := record.Map(content, "message")
	if _, shown := content["item"]; shown || record.Map(content, "current_event") == nil ||
		message["kind"] != "RESEARCH" || message["card_kind"] != "FULL" || message["card_sent_at"] != "2026-12-24T00:00:00Z" ||
		content["research"] != researchText(30, 25, false, false) {
		t.Fatalf("content is %v", content)
	}
	if _, shown := content["wake"]; shown {
		t.Fatalf("content is %v", content)
	}
	turnTimes(t, content, record.Record{
		"started_at": "2026-12-24T00:47:00Z", "publish_by": "2026-12-24T01:12:00Z", "ends_at": "2026-12-24T01:17:00Z",
	})
	research["resumed"] = true
	if resumed := w.shown(contracts.Research, research); resumed["research"] != researchText(30, 25, true, false) {
		t.Fatalf("content is %v", resumed)
	}
	research["final"], research["turn_minutes"], research["undisturbed"] = true, 5.0, true
	last := w.shown(contracts.Research, research)
	if last["research"] != researchText(5, 4, true, true) || !strings.Contains(record.Str(last, "research"), "Publish now what you have") {
		t.Fatalf("content is %v", last)
	}
	if _, shown := record.Map(last, "message")["undisturbed"]; shown {
		t.Fatalf("content is %v", last)
	}
	turnTimes(t, last, record.Record{
		"started_at": "2026-12-24T00:47:00Z", "publish_by": "2026-12-24T00:51:00Z", "ends_at": "2026-12-24T00:52:00Z",
	})
}

func TestAScheduleWakeCarriesItsQuestionAndItsTimes(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("Body"))
	w.addEvent(extraction{Statement: "S", Certainty: "HIGH", Freshness: "FRESH"}, testkit.Now())
	minutes, due := int32(30), testkit.Now().Add(time.Hour)
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: "CND-SCHEDULE", EventID: eventID, Kind: rows.WatchSchedule, Origin: "ANALYST", Text: "Did they confirm?",
			DueAt: &due, Status: rows.WatchArmed, ExpiresAt: testkit.Now().Add(48 * time.Hour), CreatedAt: testkit.Now(),
			EveryMin: &minutes,
		})
	})
	raw, err := json.Marshal(rows.WakePayload{
		Kind: "SCHEDULE_WAKE", EventID: eventID, WatchID: "CND-SCHEDULE", Question: "Did they confirm?", EveryMinutes: 30,
		TickAt: "2026-12-24T00:30:00Z", EndsAt: "2026-12-26T00:00:00Z",
	})
	must(t, err)
	payload, err := record.DecodeRecord(raw)
	must(t, err)
	started := testkit.Now().Add(95 * time.Minute)
	w.session.TurnStartedAt = &started
	text, err := w.message(contracts.ScheduleWake, payload)
	must(t, err)
	content, err := record.DecodeRecord([]byte(text))
	must(t, err)
	message := record.Map(content, "message")
	if _, shown := content["item"]; shown || record.Map(content, "current_event") == nil || content["wake"] != wakeText(10) ||
		message["kind"] != "SCHEDULE_WAKE" || message["question"] != "Did they confirm?" ||
		message["tick_at"] != "2026-12-24T00:30:00Z" || message["ends_at"] != "2026-12-26T00:00:00Z" ||
		strings.Contains(text, "CND-SCHEDULE") {
		t.Fatalf("content is %s", text)
	}
	if every, _ := record.Int(message, "every_minutes"); every != 30 {
		t.Fatalf("content is %s", text)
	}
	turnTimes(t, content, record.Record{"started_at": "2026-12-24T01:35:00Z", "ends_at": "2026-12-24T01:45:00Z"})
}

type given struct {
	brief record.Record
	fail  error
	asked []string
}

func (g *given) Brief(_ context.Context, _ store.Querier, itemID string) (record.Record, error) {
	g.asked = append(g.asked, itemID)
	return g.brief, g.fail
}

func TestOnlyTheFirstMessageOfAnItemCarriesTheBrief(t *testing.T) {
	w := newWorld(t)
	w.addItems(article("Body"))
	w.addEvent(extraction{Statement: "S", Certainty: "HIGH", Freshness: "FRESH"}, testkit.Now())
	g := &given{brief: record.Record{
		"open_events": []any{record.Record{"event_key": eventID, "statement": "S"}},
		"tokens":      []any{record.Record{"token_id": "bitcoin:BTC", "price": nil}},
	}}
	w.context.brief = g
	text, err := w.message(contracts.NewItem, record.Record{"kind": "NEW_ITEM", "session_id": sessionID, "item_id": itemOne})
	must(t, err)
	if !strings.Contains(text, `"brief":{"open_events":[{"event_key":"`+eventID+`","statement":"S"}],"tokens":[{"price":null,"token":"Bitcoin (BTC) · bitcoin:BTC"}]}`) {
		t.Fatal(text)
	}
	text, err = w.message(contracts.ItemAdded, record.Record{"kind": "ITEM_ADDED", "session_id": sessionID, "item_id": itemOne})
	must(t, err)
	if strings.Contains(text, `"brief"`) || len(g.asked) != 1 || g.asked[0] != itemOne {
		t.Fatal(g.asked, text)
	}
	g.fail = context.Canceled
	if _, err := w.message(contracts.NewItem, record.Record{"kind": "NEW_ITEM", "item_id": itemOne}); err == nil {
		t.Fatal("a failure of the brief is hidden")
	}
}
