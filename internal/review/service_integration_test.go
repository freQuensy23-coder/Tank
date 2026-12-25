//go:build integration

package review

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var opened = time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC)

type world struct {
	service *Service
	store   *store.Store
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{store: testkit.Postgres(t)}
	service, err := New(w.store)
	must(t, err)
	w.service = service
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (w world) write(t *testing.T, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, w.store.InTx(testkit.Context(t), fn))
}

func (w world) event(t *testing.T, id string, class rows.EventClass, known time.Time) {
	t.Helper()
	e := rows.Event{
		EventID: id, Statement: "statement of " + id, TokenIDs: []string{"T1"}, Lifecycle: rows.LifecycleOpen, Stage: "LIVE",
		Certainty: "HIGH", KnownAt: known, LastNewsAt: known,
	}
	if class != "" {
		e.Class, e.MajorAt = &class, &known
	}
	w.write(t, func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, e) })
}

func (w world) card(t *testing.T, eventID string, version int32, created time.Time, change func(*rows.Card)) {
	t.Helper()
	c := rows.Card{
		EventID: eventID, Version: version, Kind: rows.CardFull, Class: rows.ClassMajor, TokenIDs: []string{"T1"},
		Body: rows.CardBody{Text: "START"}, Evidence: record.Record{}, Build: "b1", CreatedAt: created,
	}
	if change != nil {
		change(&c)
	}
	w.write(t, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddCard(ctx, tx, c) })
}

func (w world) deliver(t *testing.T, eventID string, version int32, status string, sent *time.Time) {
	t.Helper()
	_, err := w.store.Exec(testkit.Context(t), `INSERT INTO tank.telegram_messages
	(direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, attempts, created_at, sent_at)
VALUES ('OUT', 'CARD', $1, -100, $2, $3, $4, $5, 2, $6, $7)`,
		rows.TelegramKeyCard(eventID, version), 1000*int64(eventID[len(eventID)-1]-'1')+int64(version)+500, eventID, version, status, opened, sent)
	must(t, err)
}

func plain(t *testing.T, value any) record.Record {
	t.Helper()
	data, err := record.Dumps(value, record.Style{})
	must(t, err)
	decoded, err := record.DecodeRecord(data)
	must(t, err)
	return decoded
}

func compact(t *testing.T, value any) string {
	t.Helper()
	data, err := record.Dumps(value, record.Style{SortKeys: true})
	must(t, err)
	return string(data)
}

func expect(t *testing.T, what string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func refused(t *testing.T, err error, kind, text string) {
	t.Helper()
	if err == nil || err.Error() != text || fault.KindOf(err) != kind {
		t.Fatalf("got %s %v, want %s %s", fault.KindOf(err), err, kind, text)
	}
}

func TestListPagesOfEqualTimesNeitherLoseNorRepeatACard(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"b", "a:1", "B"} {
		w.event(t, id, "", opened)
		for version := range int32(3) {
			w.card(t, id, version+1, opened, nil)
		}
	}
	w.card(t, "b", 4, opened.Add(time.Hour), nil)
	var seen []string
	page := Page{Limit: 2}
	for {
		found, err := w.service.List(testkit.Context(t), page)
		must(t, err)
		document := plain(t, found)
		for _, card := range record.List(document, "cards") {
			row := card.(record.Record)
			seen = append(seen, fmt.Sprintf("%s:%v", row["event_id"], row["version"]))
		}
		next := record.Path(document, "pagination", "next_after")
		expect(t, "has_more", record.Path(document, "pagination", "has_more"), next != nil)
		if next == nil {
			break
		}
		page.After, err = ParseCursor(compact(t, next))
		must(t, err)
	}
	expect(t, "cards", strings.Join(seen, " "), "B:1 B:2 B:3 a:1:1 a:1:2 a:1:3 b:1 b:2 b:3 b:4")
	later := opened.Add(time.Minute)
	for name, c := range map[string]struct {
		page Page
		want int
	}{
		"event":    {Page{Limit: 100, EventID: "b"}, 4},
		"versions": {Page{Limit: 100, EventID: "b", Versions: []int32{2, 4, 9}}, 2},
		"since":    {Page{Limit: 100, Since: &later}, 1},
		"until":    {Page{Limit: 100, Until: &later}, 9},
		"at start": {Page{Limit: 100, Since: &opened, Until: &opened}, 0},
	} {
		found, err := w.service.List(testkit.Context(t), c.page)
		must(t, err)
		expect(t, name, record.Path(plain(t, found), "pagination", "returned"), c.want)
	}
	for _, limit := range []int{0, 10001} {
		_, err := w.service.List(testkit.Context(t), Page{Limit: limit})
		refused(t, err, "ValueError", "limit must be 1..10000")
	}
}

func TestTheLabelsOfThePastStayReadable(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	w.event(t, "E1", "", opened)
	w.event(t, "silent", "", opened)
	w.card(t, "E1", 1, opened, func(c *rows.Card) {
		c.Reviews = []rows.Review{{At: "2026-12-24T00:00:01Z", Label: "CATCH", Reviewer: "bob"}}
	})
	notes := "seen twice"
	w.card(t, "E1", 2, opened, func(c *rows.Card) {
		c.Reviews = []rows.Review{{At: "2026-12-24T00:00:00Z", Label: "NOISE", Reviewer: "ann", Notes: notes, Reason: &notes}}
	})
	_, err := w.store.Exec(ctx, `UPDATE tank.events SET reviews =
	'[{"at": "2026-12-24T00:00:02Z", "label": "MISS", "reviewer": "eve", "notes": "no card", "reason": "OLD_NEWS", "miss_reason": "OLD_NEWS"}]'
WHERE event_id = 'silent'`)
	must(t, err)
	shown, err := w.service.Show(ctx, Page{EventID: "E1", Limit: 100})
	must(t, err)
	expect(t, "card labels", compact(t, plain(t, shown)["reviews"]), `[{"at": "2026-12-24T00:00:00Z", "label": "NOISE", "miss_reason": null, "notes": "seen twice", "reason": "seen twice", "reviewer": "ann", "version": 2}, {"at": "2026-12-24T00:00:01Z", "label": "CATCH", "miss_reason": null, "notes": "", "reason": null, "reviewer": "bob", "version": 1}]`)
	shown, err = w.service.Show(ctx, Page{EventID: "silent", Limit: 100})
	must(t, err)
	expect(t, "event labels", compact(t, plain(t, shown)["reviews"]), `[{"at": "2026-12-24T00:00:02Z", "label": "MISS", "miss_reason": "OLD_NEWS", "notes": "no card", "reason": "OLD_NEWS", "reviewer": "eve", "version": null}]`)
}

func TestShowGivesTheEvidenceAndTheDeliveryOfACard(t *testing.T) {
	w := newWorld(t)
	w.event(t, "E1", rows.ClassMajor, opened)
	w.write(t, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddAnalysis(ctx, tx, rows.Analysis{
			AnalysisID: "A1", EventID: "E1", TokenID: "T1", Cutoff: opened, CreatedAt: opened, Truth: record.Record{}, Build: "b1",
		})
	})
	w.card(t, "E1", 1, opened, func(c *rows.Card) {
		c.AnalysisIDs, c.Evidence = []string{"A1"}, record.Record{"decisions": record.Record{"T1": record.Record{"action": "START"}}}
	})
	w.card(t, "E1", 2, opened, func(c *rows.Card) { c.Kind, c.Evidence = rows.CardFirst, record.Record{"class": "MAJOR"} })
	sent := opened.Add(90 * time.Second)
	w.deliver(t, "E1", 1, "SENT", &sent)
	shown, err := w.service.Show(testkit.Context(t), Page{EventID: "E1", Limit: 100})
	must(t, err)
	versions := record.List(plain(t, shown), "versions")
	old, short := versions[0].(record.Record), versions[1].(record.Record)
	expect(t, "an old card", compact(t, old["evidence"]), `{"payload": {"decisions": {"T1": {"action": "START"}}}, "reason": null, "valid": true}`)
	expect(t, "delivery", compact(t, old["delivery"]), `{"attempts": 2, "created_at": "2026-10-01T00:00:00Z", "error": null, "message_id": 501, "sent_at": "2026-10-01T00:01:30Z", "status": "SENT"}`)
	expect(t, "a short card", compact(t, short["evidence"]), `{"payload": {"class": "MAJOR"}, "reason": null, "valid": true}`)
	expect(t, "no delivery", short["delivery"], nil)
}

func TestShowNamesAMissingAnalysis(t *testing.T) {
	w := newWorld(t)
	w.event(t, "E1", "", opened)
	w.card(t, "E1", 1, opened, func(c *rows.Card) { c.AnalysisIDs, c.Evidence = []string{"gone"}, record.Record{} })
	shown, err := w.service.Show(testkit.Context(t), Page{EventID: "E1", Limit: 1})
	must(t, err)
	version := record.List(plain(t, shown), "versions")[0].(record.Record)
	expect(t, "evidence", compact(t, version["evidence"]), `{"payload": null, "reason": "MISSING_ANALYSIS", "valid": false}`)
	shown, err = w.service.Show(testkit.Context(t), Page{EventID: "nobody", Limit: 1})
	must(t, err)
	expect(t, "unknown", compact(t, plain(t, shown)), `{"pagination": {"has_more": false, "limit": 1, "next_after": null, "returned": 0}, "reviews": [], "subject": "nobody", "versions": []}`)
}
