//go:build integration

package review

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var opened = time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC)

type world struct {
	*testing.T
	service *Service
	store   *store.Store
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{T: t, store: testkit.Postgres(t)}
	service, err := New(w.store)
	w.must(err)
	w.service = service
	for _, id := range []string{"E1", "E2"} {
		w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ($1, 's', 'OPEN', $2, $2)`, id, opened)
		w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('S' || $1, $1, 'OPEN', $2, $2, '{}', 'm', 'p')`, id, opened)
	}
	return w
}

func (w world) must(err error) {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
}

func (w world) exec(sql string, args ...any) {
	w.Helper()
	_, err := w.store.Exec(testkit.Context(w), sql, args...)
	w.must(err)
}

func (w world) decide(id, eventID string, send bool, created time.Time) {
	w.Helper()
	d := rows.Decision{
		DecisionID: id, EventID: eventID, SessionID: "S" + eventID, NewsKey: "telegram:" + id, Send: send, Reason: "why " + id,
		Model: "m", PromptVersion: "p", Build: "b", CreatedAt: created,
	}
	if send {
		text, source := "text of "+id, "https://a.example/"+id
		d.Text, d.SourceURL = &text, &source
	}
	w.must(w.store.InTx(testkit.Context(w), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddDecision(ctx, tx, d)
	}))
}

func (w world) list(page Page) Listed {
	w.Helper()
	found, err := w.service.List(testkit.Context(w), page)
	w.must(err)
	return found
}

func ids(listed Listed) string {
	found := make([]string, len(listed.Decisions))
	for i, d := range listed.Decisions {
		found[i] = d.DecisionID
	}
	return strings.Join(found, " ")
}

func TestPagesOfEqualTimesNeitherLoseNorRepeatADecision(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"b", "a:1", "B", "a", "c"} {
		w.decide(id, "E1", id != "c", opened)
	}
	w.decide("A", "E2", false, opened.Add(time.Hour))
	var seen []string
	page := Page{Limit: 2}
	for {
		found := w.list(page)
		seen = append(seen, ids(found))
		if found.Pagination.HasMore != (found.Pagination.NextAfter != nil) || found.Pagination.Returned != len(found.Decisions) {
			t.Fatalf("got %+v", found.Pagination)
		}
		if found.Pagination.NextAfter == nil {
			break
		}
		text, err := json.Marshal(found.Pagination.NextAfter)
		w.must(err)
		page.After, err = ParseCursor(string(text))
		w.must(err)
	}
	if got := strings.Join(seen, " | "); got != "B a | a:1 b | c A" {
		t.Fatalf("got %s", got)
	}
}

func TestDecisionsAreFiltered(t *testing.T) {
	w := newWorld(t)
	w.decide("D1", "E1", true, opened)
	w.decide("D2", "E1", false, opened.Add(time.Minute))
	w.decide("D3", "E2", true, opened.Add(2*time.Minute))
	later, yes, no := opened.Add(time.Minute), true, false
	for name, c := range map[string]struct {
		page Page
		want string
	}{
		"all":      {Page{}, "D1 D2 D3"},
		"story":    {Page{EventID: "E1"}, "D1 D2"},
		"unknown":  {Page{EventID: "nobody"}, ""},
		"since":    {Page{Since: &later}, "D2 D3"},
		"until":    {Page{Until: &later}, "D1"},
		"empty":    {Page{Since: &opened, Until: &opened}, ""},
		"sent":     {Page{Sent: &yes}, "D1 D3"},
		"not sent": {Page{Sent: &no}, "D2"},
		"together": {Page{EventID: "E1", Sent: &yes, Since: &opened, Until: &later}, "D1"},
	} {
		c.page.Limit = 100
		if got := ids(w.list(c.page)); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	for _, limit := range []int{0, 10001} {
		_, err := w.service.List(testkit.Context(t), Page{Limit: limit})
		if err == nil || err.Error() != "limit must be 1..10000" || fault.KindOf(err) != "ValueError" {
			t.Errorf("limit %d: got %v", limit, err)
		}
	}
}

func TestADecisionIsShownWithItsDelivery(t *testing.T) {
	w := newWorld(t)
	w.decide("D1", "E1", true, opened)
	w.decide("D2", "E1", false, opened.Add(time.Minute))
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, decision_id, status, attempts, created_at, sent_at)
VALUES ('OUT', 'ALERT', 'alert:D1', -100, 501, 'E1', 'D1', 'SENT', 2, $1, $2)`, opened, opened.Add(90*time.Second))
	got, err := json.MarshalIndent(w.list(Page{Limit: 100}), "", " ")
	w.must(err)
	want := `{
 "decisions": [
  {
   "decision_id": "D1",
   "event_id": "E1",
   "session_id": "SE1",
   "news_key": "telegram:D1",
   "item_id": null,
   "milestone_id": null,
   "send": true,
   "text": "text of D1",
   "source_url": "https://a.example/D1",
   "reason": "why D1",
   "model": "m",
   "prompt_version": "p",
   "build": "b",
   "created_at": "2026-10-01T00:00:00Z",
   "delivery": {
    "status": "SENT",
    "attempts": 2,
    "error": null,
    "message_id": 501,
    "sent_at": "2026-10-01T00:01:30Z"
   }
  },
  {
   "decision_id": "D2",
   "event_id": "E1",
   "session_id": "SE1",
   "news_key": "telegram:D2",
   "item_id": null,
   "milestone_id": null,
   "send": false,
   "text": null,
   "source_url": null,
   "reason": "why D2",
   "model": "m",
   "prompt_version": "p",
   "build": "b",
   "created_at": "2026-10-01T00:01:00Z",
   "delivery": null
  }
 ],
 "pagination": {
  "limit": 100,
  "returned": 2,
  "has_more": false,
  "next_after": null
 }
}`
	if string(got) != want {
		t.Fatalf("got %s", got)
	}
}
