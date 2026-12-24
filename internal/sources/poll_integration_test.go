//go:build integration

package sources

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func official() any { return sourceOf("S05", feedOf("https://e.org/rss", "rss")) }

func TestTheFirstReadIsTheBaselineAndLaterEntriesAreNews(t *testing.T) {
	w := newWorld(t, official())
	w.site.on("/rss", answer(rss(release("b"), release("a")), "ETag", `"1"`, "Last-Modified", "Wed"))
	w.poll("S05", 0)
	same(t, w.items(), "a BASELINE | b BASELINE")
	same(t, w.state(0), `{"etag":"\"1\"","last_modified":"Wed"} ok 0s [true] error -`)
	if w.cards.take() != 0 {
		t.Error("a baseline row has an Ops card")
	}
	w.site.on("/rss", answer(rss(release("c"), release("b"), release("a"))))
	w.clock.Advance(time.Minute)
	w.poll("S05", 0)
	same(t, w.items(), "a BASELINE | b BASELINE | c NEW")
	same(t, w.state(0), `{} ok 1m0s [true true] error -`)
	item := w.item("c")
	if w.cards.take() != 1 || *item.Relevance != 1 || item.ScoredAt != nil || *item.Body != "Body of c" || item.Priority != 1 ||
		!item.ObservedAt.Equal(w.clock.Now()) || !item.NextAttemptAt.Equal(w.clock.Now()) {
		t.Errorf("%+v", item)
	}
	if lines := w.logs.take("source feed read"); len(lines) != 2 || !strings.Contains(lines[1], "feed=S05:0 ok=true") {
		t.Error(lines)
	}
}

func TestPort_raw_first_dedup_and_conditional_get(t *testing.T) {
	w := newWorld(t, official())
	w.site.on("/rss", func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"1"` && r.Header.Get("If-Modified-Since") == "Wed" {
			rw.WriteHeader(http.StatusNotModified)
			return
		}
		answer(rss(release("a")), "ETag", `"1"`, "Last-Modified", "Wed")(rw, r)
	})
	w.poll("S05", 0)
	before := w.state(0)
	w.clock.Advance(time.Minute)
	w.poll("S05", 0)
	same(t, w.state(0), strings.Replace(before, "0s [true]", "1m0s [true true]", 1))
	if lines := w.logs.take("unchanged=true"); len(lines) != 1 {
		t.Error(lines)
	}
}

func TestAFailedTransactionLeavesNothingAndTheNextReadFindsTheSame(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.site.on("/rss", answer(rss(release("b"), release("a")), "ETag", `"1"`))
	w.cards.refuse(errPlanned)
	w.poll("S05", 0)
	same(t, w.items(), "")
	same(t, w.state(0), `{} ok -1h0m0s [false] error planned failure`)
	w.cards.refuse(nil)
	w.restart()
	w.poll("S05", 0)
	same(t, w.items(), "a NEW | b NEW")
	w.restart()
	w.poll("S05", 0)
	same(t, w.items(), "a NEW | b NEW")
	if w.cards.take() != 2 {
		t.Error("the entries need one card each")
	}
}

func TestPort_malformed_index_entry_does_not_starve_valid_sibling_or_advance_validators(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	entries := []news{{title: "No identity"}}
	for _, id := range strings.Fields("a b c d e f g h i") {
		entries = append(entries, release(id))
	}
	w.site.on("/rss", answer(rss(entries...), "ETag", `"1"`))
	w.poll("S05", 0)
	if got := strings.Count(w.items(), "NEW"); got != 9 {
		t.Error(got)
	}
	same(t, w.notices.take(), "S05 ENTRY_WITHOUT_ID_OR_URL")
	same(t, w.state(0), `{} ok 0s [true] error ENTRY_WITHOUT_ID_OR_URL`)
	reported := w.feed(0).ReportedErrors
	w.poll("S05", 0)
	same(t, w.notices.take(), "")
	if again := w.feed(0).ReportedErrors; len(again) != 1 || len(reported) != 1 {
		t.Error(reported, again)
	}
}

func TestPort_failed_report_does_not_fail_acquisition_and_is_retried_next_poll(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.site.on("/rss", answer(rss(news{title: "No identity"}, release("a"))))
	w.notices.refuse(true)
	w.poll("S05", 0)
	same(t, w.items(), "a NEW")
	same(t, w.state(0), `{} ok 0s [true] error ENTRY_WITHOUT_ID_OR_URL`)
	if reported := w.feed(0).ReportedErrors; len(reported) != 0 {
		t.Error(reported)
	}
	w.notices.refuse(false)
	w.poll("S05", 0)
	same(t, w.notices.take(), "S05 ENTRY_WITHOUT_ID_OR_URL")
}

func TestAnswersOfThePublisher(t *testing.T) {
	const cursor = `{"etag":"\"1\"","x":1}`
	for name, c := range map[string]struct {
		page           http.HandlerFunc
		sleeps, failed string
		pause          time.Duration
		requests       int
	}{
		"missing":           {status(404), "", "Client error '404 Not Found'", 0, 1},
		"broken":            {status(500), "2s 4s 8s", "Server error '500 Internal Server Error'", 0, 4},
		"short pause":       {status(429, "Retry-After", "30"), "30s 30s 30s", "Client error '429 Too Many Requests'", 30 * time.Second, 4},
		"long pause":        {status(503, "Retry-After", "600"), "", "Server error '503 Service Unavailable'", 10 * time.Minute, 1},
		"very long pause":   {status(503, "Retry-After", "999999"), "", "Server error '503 Service Unavailable'", 24 * time.Hour, 1},
		"cut connection":    {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "2s 4s 8s", "", 0, 4},
		"not a feed at all": {answer("<html></html>"), "", "Invalid feed: no RSS or Atom document", 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, official())
			w.known()
			w.exec(`UPDATE tank.feeds SET cursor = $1`, cursor)
			w.site.on("/rss", c.page)
			w.poll("S05", 0)
			same(t, w.clock.sleeps(), c.sleeps)
			row := w.feed(0)
			if row.LastError == nil || !strings.Contains(*row.LastError, c.failed) || *row.LastError == "" {
				t.Errorf("error %v", row.LastError)
			}
			if !row.LastOkAt.Equal(testkit.Now().Add(-time.Hour)) || !slices.Equal(row.RecentReads, []bool{false}) {
				t.Errorf("%+v", row)
			}
			same(t, compact(t, row.Cursor), `{"x":1}`)
			if (row.NotBefore != nil) != (c.pause > 0) || c.pause > 0 && !row.NotBefore.Equal(testkit.Now().Add(c.pause)) {
				t.Errorf("not before %v", row.NotBefore)
			}
			if got := strings.Fields(w.site.calls()); len(got) != c.requests {
				t.Error(got)
			}
			if lines := w.logs.take("source feed read"); len(lines) != 1 || !strings.Contains(lines[0], "ok=false") {
				t.Error(lines)
			}
		})
	}
}

func TestARateLimitOfTankCaptureEndsThePoll(t *testing.T) {
	w := newWorld(t, sourceOf("S10", feedOf("https://www.okx.com/api/a", "json")))
	w.known()
	w.site.on("/api/a", status(429, "Retry-After", "120"))
	w.poll("S10", 0)
	row := w.feed(0)
	if row.NotBefore == nil || !row.NotBefore.Equal(testkit.Now().Add(2*time.Minute)) || *row.LastError != "tank-capture fetch: RATE_LIMITED" {
		t.Errorf("%+v", row)
	}
}

func TestPort_chronic_feed_failure_is_logged_and_kept_in_recent_reads(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.exec(`UPDATE tank.feeds SET recent_reads = array_fill(true, ARRAY[50])`)
	w.site.on("/rss", status(500))
	for range 3 {
		w.poll("S05", 0)
	}
	want := append(slices.Repeat([]bool{true}, 47), false, false, false)
	if got := w.feed(0).RecentReads; !slices.Equal(got, want) {
		t.Error(got)
	}
	if lines := w.logs.take("source feed read"); len(lines) != 3 {
		t.Error(lines)
	}
}

func TestTextThatPostgreSQLRefusesDoesNotStopTheOthers(t *testing.T) {
	w := newWorld(t, sourceOf("S10", feedOf("https://e.org/list", "json")))
	w.known()
	long := strings.Repeat("x", 3500)
	w.site.on("/list", answer(`{"code":"0","data":[{"details":[
		{"title":"Zero\u0000 byte","url":"https://e.org/1","pTime":"1792238400000","annType":"a\u0000b"},
		{"title":"Long address","url":"https://e.org/`+long+`","pTime":"1792238400000"},
		{"title":"Plain","url":"https://e.org/2","pTime":"1792238400000"}]}]}`))
	w.poll("S10", 0)
	same(t, w.list(`SELECT title || ' ' || length(external_id) FROM tank.items ORDER BY title`, nil),
		"Long address 64 | Plain 29 | Zero byte 29")
	if item := w.item("https://e.org/1|1792238400000"); item.Meta["announcement_type"] != "ab" {
		t.Error(item.Meta)
	}
}

func TestAnEntryWithoutContentIsReportedOnce(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.site.on("/rss", answer(rss(news{id: "empty"}, release("a"))))
	w.poll("S05", 0)
	w.poll("S05", 0)
	same(t, w.items(), "a NEW")
	same(t, w.notices.take(), "S05 INVALID_PUBLISHER_ENTRY")
	same(t, *w.feed(0).LastError, "INVALID_PUBLISHER_ENTRY: Source entry has no normalized content")
}

func TestPort_content_duplicate_counts_once_and_is_remembered_by_the_feed(t *testing.T) {
	w := newWorld(t, official(), sourceOf("S30", feedOf("https://e.org/news", "rss")))
	w.known()
	copied := news{id: "copy", title: "Release a", text: "Body of a"}
	w.site.on("/rss", answer(rss(copied, release("a"))))
	w.site.on("/news", answer(rss(news{id: "third", title: "Release  a", text: "Body of a"})))
	w.read()
	w.read()
	same(t, w.items(), "a NEW | copy DUPLICATE | third DUPLICATE")
	original := w.item("a").ItemID
	for _, id := range []string{"copy", "third"} {
		if item := w.item(id); *item.DuplicateOf != original || *item.Body != "Body of a" || item.Relevance != nil {
			t.Errorf("%+v", item)
		}
	}
	if w.cards.take() != 1 {
		t.Error("a duplicate has an Ops card")
	}
	if lines := w.logs.take("merged as a duplicate"); len(lines) != 2 || !strings.Contains(lines[0], original) {
		t.Error(lines)
	}
}

func TestPort_templated_release_on_a_new_date_is_a_new_item_not_a_duplicate(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	statement := func(id, date string) news { return news{id, "Statement", "Same text", date} }
	w.site.on("/rss", answer(rss(
		statement("next-day", "Wed, 23 Dec 2026 11:00:00 GMT"), statement("late", "Wed, 23 Dec 2026 10:00:00 GMT"),
		statement("first", "Tue, 22 Dec 2026 10:00:00 GMT"))))
	w.poll("S05", 0)
	same(t, w.items(), "first NEW | late DUPLICATE | next-day NEW")
}

func TestEvidenceIsNoOriginalAndABaselineRowIs(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.site.on("/rss", answer(rss(release("a"))))
	w.poll("S05", 0)
	hash := *w.item("a").ContentHash
	admin := testkit.Admin(t, w.env.Store)
	for status, want := range map[rows.ItemStatus]rows.ItemStatus{
		rows.ItemEvidence: rows.ItemNew, rows.ItemBaseline: rows.ItemDuplicate, rows.ItemDone: rows.ItemDuplicate,
	} {
		_, err := admin.Exec(w.ctx(), `TRUNCATE tank.items CASCADE`)
		must(t, err)
		must(t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.Insert(ctx, tx, rows.Item{
				ItemID: "old", SourceID: "X", ExternalID: "old", ContentHash: &hash, Status: status, ObservedAt: testkit.Now(),
			})
			return err
		}))
		w.poll("S05", 0)
		if got := w.item("a").Status; got != want {
			t.Errorf("after %s: %s", status, got)
		}
	}
}

func TestTheSameTextsInTwoFeedsAtTheSameTime(t *testing.T) {
	var sources []any
	for _, id := range []string{"S05", "S06"} {
		sources = append(sources, sourceOf(id, feedOf("https://e.org/"+id, "rss")))
	}
	w := newWorld(t, sources...)
	w.known()
	var first, second []news
	for _, name := range strings.Fields("a b c d e f g h") {
		first = append(first, news{"1" + name, "Release " + name, "Text", ""})
		second = append(second, news{"2" + name, "Release " + name, "Text", ""})
	}
	slices.Reverse(second)
	w.site.on("/S05", answer(rss(first...)))
	w.site.on("/S06", answer(rss(second...)))
	var both sync.WaitGroup
	both.Go(func() { w.poll("S05", 0) })
	both.Go(func() { w.poll("S06", 0) })
	both.Wait()
	same(t, w.list(`SELECT string_agg(status, ' ' ORDER BY status) FROM tank.items GROUP BY content_hash`, nil),
		strings.TrimSuffix(strings.Repeat("DUPLICATE NEW | ", 8), " | "))
	same(t, w.state(0)+w.state(1), strings.Repeat("{} ok 0s [true] error -", 2))
}

func TestFilteredSourcesWaitForTheFilterAndFilingsAreChosen(t *testing.T) {
	atom := func(entries ...string) string {
		out := `<feed xmlns="http://www.w3.org/2005/Atom"><title>x</title>`
		for _, title := range entries {
			out += `<entry><id>` + title + `</id><title>` + title + `</title><link href="https://github.com/a/b/x"/></entry>`
		}
		return out + `</feed>`
	}
	w := newWorld(t, sourceOf("S30", feedOf("https://e.org/news", "rss")), sourceOf("S02", feedOf("https://e.org/filings", "atom")),
		sourceOf("S25", feedOf("https://github.com/A/B/releases.atom", "atom", "subtype", "releases"),
			feedOf("https://github.com/A/B/commits/main.atom", "atom", "subtype", "commits")))
	w.known()
	w.site.on("/news", answer(rss(release("a"))))
	w.site.on("/filings", answer(atom("S-1 - Grayscale Ethereum Trust", "S-1 - Plain Bakery")))
	w.site.on("/A/B/releases.atom", answer(atom("v1")))
	w.site.on("/A/B/commits/main.atom", answer(atom("fix")))
	w.read()
	same(t, w.list(`SELECT concat_ws(' ', external_id, priority, coalesce(relevance::text, '-'), meta->>'author_organization',
		meta->>'repository') FROM tank.items ORDER BY source_id, external_id`, nil),
		"S-1 - Grayscale Ethereum Trust 1 1 | fix 2 - A a/b | v1 1 1 A a/b | a 2 -")
}

func TestAnImportedCursorContinuesWithoutOldNews(t *testing.T) {
	w := newWorld(t, sourceOf("S03", feedOf("https://www.federalregister.gov/api/v1/documents.json", "json")))
	w.exec(`UPDATE tank.feeds SET last_ok_at = $1, last_poll_at = $1, cursor = '{"boundary": "2"}'`, w.clock.Now().Add(-time.Hour))
	w.site.on("/api/v1/documents.json", answer(documents("", "3", "2", "1")))
	w.poll("S03", 0)
	same(t, w.items(), "2 NEW | 3 NEW")
	same(t, w.state(0), `{"boundary":"3"} ok 0s [true] error -`)
}

func TestAReadThatCannotBeStoredIsAFailedRead(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "x"}'`)
	w.site.on("/rss", answer(rss(release("a")), "ETag", `"1"`))
	w.cards.refuse(errPlanned)
	w.poll("S05", 0)
	same(t, w.items(), "")
	same(t, w.state(0), `{"boundary":"x"} ok -1h0m0s [false] error planned failure`)
	if lines := w.logs.take("source feed read"); len(lines) != 1 || !strings.Contains(lines[0], "ok=false") {
		t.Error(lines)
	}
}

func TestTheFeedRowIsWrittenBeforeTheOpsCard(t *testing.T) {
	w := newWorld(t, official(), releases())
	w.known()
	var reads []int
	w.cards.look = func(ctx context.Context, tx store.Tx) {
		n, _, err := store.One[int](ctx, tx, `SELECT sum(cardinality(recent_reads))::int FROM tank.feeds`, nil)
		if err != nil {
			t.Error(err)
		}
		reads = append(reads, n)
	}
	w.site.on("/rss", answer(rss(release("a"))))
	w.poll("S05", 0)
	w.discover("S08", "/press-releases", links(release1))
	w.site.on(release1, answer(authored("Text.")))
	w.readArticles()
	w.exec(`UPDATE tank.items SET status = 'NEW', content_hash = NULL, body = NULL, relevance = NULL, attempts = 199,
		observed_at = observed_at - interval '2 days' WHERE source_id = 'S08'`)
	w.site.on(release1, status(404))
	w.readArticles()
	if !slices.Equal(reads, []int{1, 3, 4}) {
		t.Error(reads)
	}
}
