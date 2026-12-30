//go:build integration

package modelctx

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var newItem = rows.ItemPayload{Kind: "NEW_ITEM", ItemID: itemID}

func TestParity_item_of_a_message(t *testing.T) {
	golden.Run(t, "testdata/golden/messages.jsonl.gz", map[string]func(golden.Case) (any, error){
		"item": func(c golden.Case) (any, error) {
			var given []givenItem
			if err := json.Unmarshal(c.Args, &given); err != nil {
				return nil, err
			}
			w := newWorld(t)
			w.addItem(given[0])
			content, _ := w.shown(contracts.NewItem, newItem)
			return content["item"], nil
		},
	}, golden.CompareOptions{})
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

func (w *world) addMilestone() {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddMilestone(ctx, tx, rows.Milestone{
			MilestoneID: milestoneID, EventID: eventID, Text: "Vote ends", DueAt: testkit.Now(),
			Status: rows.MilestoneArmed, CreatedAt: testkit.Now(),
		})
	})
}

func keys(content record.Record) string { return fmt.Sprint(slices.Sorted(maps.Keys(content))) }

func TestANewArticleComesWithItsStoryAndItsTime(t *testing.T) {
	w := newWorld(t)
	w.addItem(article("The whole text"))
	content, last := w.shown(contracts.NewItem, newItem)
	if got := keys(content); got != "[current_event item message]" {
		t.Fatal(got)
	}
	item, event := record.Map(content, "item"), record.Map(content, "current_event")
	if item["text"] != "The whole text" || item["observed_at"] != "2026-12-24T00:00:00Z" || event["statement"] != "The fee is live" {
		t.Errorf("content is %v", content)
	}
	if last != "Research this article and end with one call of decide. Time: until 2026-12-24 00:30 UTC." {
		t.Error(last)
	}
}

func TestADateNamesWhatWasExpected(t *testing.T) {
	w := newWorld(t)
	w.addMilestone()
	content, last := w.shown(contracts.Milestone, rows.MilestonePayload{
		Kind: "MILESTONE", EventID: eventID, MilestoneID: milestoneID, Text: "Vote ends", DueAt: "2026-12-24T00:00:00Z",
	})
	if got := keys(content); got != "[current_event message]" {
		t.Fatal(got)
	}
	message := record.Map(content, "message")
	if _, shown := message["milestone_id"]; shown || message["text"] != "Vote ends" || message["due_at"] != "2026-12-24T00:00:00Z" {
		t.Errorf("message is %v", message)
	}
	if !strings.HasPrefix(last, `The date "Vote ends" has come.`) {
		t.Error(last)
	}
}

func TestAContinuationShowsTheNewsAgain(t *testing.T) {
	w := newWorld(t)
	w.addItem(article("The whole text"))
	w.addMilestone()
	next := rows.ContinuePayload{
		Kind: "CONTINUE", Why: contracts.WhyNoDecision, NewsKind: "NEW_ITEM", NewsKey: "item:" + itemID, ItemID: itemID,
		SpentSeconds: 600, Used: []string{contracts.WhyNoDecision},
	}
	content, last := w.shown(contracts.Continue, next)
	if got := keys(content); got != "[current_event item message]" {
		t.Fatal(got)
	}
	message := record.Map(content, "message")
	for _, own := range []string{"news_key", "spent_seconds", "used"} {
		if _, shown := message[own]; shown {
			t.Errorf("the message shows %s: %v", own, message)
		}
	}
	if message["why"] != "NO_DECISION" || !strings.HasSuffix(last, "Go on and call decide. Time: until 2026-12-24 00:20 UTC.") {
		t.Errorf("message is %v, %s", message, last)
	}

	next.NewsKind, next.NewsKey, next.ItemID, next.MilestoneID = "MILESTONE", "milestone:"+milestoneID, "", milestoneID
	next.Why, next.SpentSeconds = contracts.WhyTimeLimit, 1800
	content, last = w.shown(contracts.Continue, next)
	date := record.Map(content, "milestone")
	if got := keys(content); got != "[current_event message milestone]" || date["text"] != "Vote ends" || date["due_at"] != "2026-12-24T00:00:00Z" {
		t.Errorf("content is %v", content)
	}
	if !strings.HasSuffix(last, "This turn ends at 2026-12-24 00:05 UTC.") {
		t.Error(last)
	}
}

func TestAMessageNeedsATurnAStoryAndAKind(t *testing.T) {
	w := newWorld(t)
	content, _ := w.shown(contracts.NewItem, newItem)
	if item, present := content["item"]; !present || item != nil {
		t.Errorf("an unknown item is shown: %v", content)
	}
	if _, err := w.message(contracts.UserQuestion, rows.QuestionPayload{Kind: "USER_QUESTION"}); err == nil ||
		err.Error() != "An input of kind USER_QUESTION has no text of this kind" {
		t.Errorf("error is %v", err)
	}
	w.session.EventID = "EVT-00000000000000000000000002"
	if _, err := w.message(contracts.NewItem, newItem); err == nil {
		t.Error("a message without a story")
	}
	w.session.EventID, w.session.TurnStartedAt = eventID, nil
	if _, err := w.message(contracts.NewItem, newItem); err == nil || !strings.Contains(err.Error(), "has no turn") {
		t.Errorf("a message outside a turn: %v", err)
	}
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
	w.addItem(article("Body"))
	g := &given{brief: record.Record{
		"open_events": []any{record.Record{"event_key": eventID, "statement": "S"}},
		"tokens":      []any{record.Record{"token_id": "bitcoin:BTC", "price": nil}},
	}}
	w.context.brief = g
	text, err := w.message(contracts.NewItem, newItem)
	must(t, err)
	if !strings.Contains(text, `"brief":{"open_events":[{"event_key":"`+eventID+`","statement":"S"}],"tokens":[{"price":null,"token":"Bitcoin (BTC) · bitcoin:BTC"}]}`) {
		t.Fatal(text)
	}
	text, err = w.message(contracts.ItemAdded, rows.ItemPayload{Kind: "ITEM_ADDED", ItemID: itemID, EventID: eventID})
	must(t, err)
	if strings.Contains(text, `"brief"`) || len(g.asked) != 1 || g.asked[0] != itemID {
		t.Fatal(g.asked, text)
	}
	g.fail = context.Canceled
	if _, err := w.message(contracts.NewItem, newItem); err == nil {
		t.Fatal("a failure of the brief is hidden")
	}
}
