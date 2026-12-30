package eventdom_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

var now = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
}

func story() eventsdb.Snapshot {
	title, url, text, source, sent := "Vote passed", "https://a.example/1", "Uniswap turns the fee on.", "https://a.example/2", rows.TelegramSent
	delivered := now.Add(time.Minute)
	return eventsdb.Snapshot{
		Event: rows.Event{
			EventID: "EVT-1", Statement: "Uniswap votes on the fee", TokenIDs: []string{"uniswap:UNI"},
			Entities: []rows.Entity{{EntityID: "uniswap", Name: "Uniswap"}}, KnownAt: now,
		},
		Articles: []rows.Item{{ItemID: "ITM-1", SourceID: "S01", Title: &title, URL: &url, ObservedAt: now}, {SourceID: "S02", ObservedAt: now}},
		Decisions: []eventsdb.StoryDecision{
			{Decision: rows.Decision{Send: true, Text: &text, SourceURL: &source, Reason: "new", CreatedAt: now}, Delivery: &sent, DeliveredAt: &delivered},
			{Decision: rows.Decision{Reason: "known since May", CreatedAt: now}},
		},
		Milestones: []rows.Milestone{{MilestoneID: "MST-1", Text: "Vote ends", DueAt: now, Status: rows.MilestoneArmed}},
	}
}

func TestTheViewHoldsWhatTheReaderHasRead(t *testing.T) {
	const at = "2026-12-24T00:00:00Z"
	same(t, eventdom.View(story()), record.Record{
		"event_key": "EVT-1", "statement": "Uniswap votes on the fee", "tokens": []string{"uniswap:UNI"},
		"entities": []string{"uniswap"}, "known_to_us_at": at,
		"articles": []any{
			record.Record{"source": "S01", "title": "Vote passed", "url": "https://a.example/1", "observed_at": at},
			record.Record{"source": "S02", "title": nil, "url": nil, "observed_at": at},
		},
		"decisions": []any{
			record.Record{
				"decided_at": at, "decision": "SEND", "text": "Uniswap turns the fee on.", "source_url": "https://a.example/2",
				"reason": "new", "delivery": "SENT", "delivered_at": "2026-12-24T00:01:00Z",
			},
			record.Record{"decided_at": at, "decision": "DO_NOT_SEND", "reason": "known since May"},
		},
		"milestones": []any{record.Record{"text": "Vote ends", "due_at": at, "status": "ARMED"}},
	})
}

func TestAnEmptyStoryHasEmptyLists(t *testing.T) {
	view := eventdom.View(eventsdb.Snapshot{Event: rows.Event{EventID: "EVT-1", KnownAt: now}})
	for _, key := range []string{"tokens", "entities"} {
		same(t, view[key], []string{})
	}
	for _, key := range []string{"articles", "decisions", "milestones"} {
		same(t, view[key], []any{})
	}
}

func TestTheViewShowsTheNewestTwentyArticles(t *testing.T) {
	var snapshot eventsdb.Snapshot
	for i := range 25 {
		snapshot.Articles = append(snapshot.Articles, rows.Item{SourceID: fmt.Sprintf("S%02d", i), ObservedAt: now})
	}
	articles := eventdom.View(snapshot)["articles"].([]any)
	same(t, len(articles), 20)
	same(t, articles[0].(record.Record)["source"], "S05")
	same(t, articles[19].(record.Record)["source"], "S24")
}

func TestTheShortViewNamesTheLastDecision(t *testing.T) {
	yes, no := true, false
	for want, last := range map[any]*bool{nil: nil, "SEND": &yes, "DO_NOT_SEND": &no} {
		same(t, eventdom.ShortView(story().Event, now, last), record.Record{
			"event_key": "EVT-1", "statement": "Uniswap votes on the fee",
			"last_activity_at": "2026-12-24T00:00:00Z", "last_decision": want,
		})
	}
}
