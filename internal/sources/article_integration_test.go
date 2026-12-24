//go:build integration

package sources

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const release1 = "/press-releases/2026/one"

func releases() any {
	return sourceOf("S08", feedOf("https://www.dtcc.com/press-releases", "html", "article_pattern", `^/press-releases/\d{4}/[a-z]+$`,
		"interval_s", 300))
}

func links(paths ...string) string {
	var out strings.Builder
	for _, path := range paths {
		out.WriteString(`<a href="` + path + `">Release ` + path + `</a>`)
	}
	return out.String()
}

func authored(text string) string {
	return `<main><h1>DTCC release</h1><div class="content-item--richtextblock"><div class="rtf">` + text + `</div></div></main>`
}

func (w *world) discover(sourceID, index, page string) {
	w.t.Helper()
	w.known()
	w.site.on(index, answer(page))
	w.poll(sourceID, 0)
}

func TestTheFilterNeverGetsARowWithoutText(t *testing.T) {
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1))
	pending := func(stage newsdb.Stage) int {
		found, err := newsdb.Due(w.ctx(), w.env.Store, stage, w.clock.Now(), nil, 10)
		must(t, err)
		return len(found)
	}
	if pending(newsdb.StageFetch) != 1 || pending(newsdb.StageFilter)+pending(newsdb.StageRoute) != 0 || w.cards.take() != 0 {
		t.Error("an entry without text goes only to the article reader")
	}
	id := "https://www.dtcc.com" + release1
	if item := w.item(id); item.Body != nil || item.ContentHash != nil || item.Relevance != nil {
		t.Errorf("%+v", item)
	}
	w.site.on(release1, answer(authored("An authored official release.")))
	w.clock.Advance(7 * time.Hour)
	w.readArticles()
	item := w.item(id)
	if item.Status != rows.ItemNew || *item.Body != "An authored official release." || *item.Relevance != 1 || item.Attempts != 0 ||
		!item.ObservedAt.Equal(testkit.Now()) || w.cards.take() != 1 {
		t.Errorf("%+v", item)
	}
	if got := w.feed(0).RecentReads; !slices.Equal(got, []bool{true, true}) {
		t.Error(got)
	}
	if lines := w.logs.take("source article read"); len(lines) != 1 || !strings.Contains(lines[0], "ok=true") {
		t.Error(lines)
	}
	w.site.calls()
	w.poll("S08", 0)
	w.readArticles()
	same(t, w.site.calls(), "/press-releases")
}

func TestTheFirstReadOfAPageFeedOpensNoArticle(t *testing.T) {
	w := newWorld(t, releases())
	w.site.on("/press-releases", answer(links(release1)))
	w.poll("S08", 0)
	w.readArticles()
	same(t, w.items(), "https://www.dtcc.com"+release1+" BASELINE")
	same(t, w.site.calls(), "/press-releases")
}

func TestPort_dtcc_official_html_only_and_zero_links_stays_degraded(t *testing.T) {
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links("/"))
	for range 2 {
		w.poll("S08", 0)
		if row := w.feed(0); !strings.Contains(*row.LastError, "No article links matched") || row.RecentReads[0] {
			t.Errorf("%+v", row)
		}
	}
}

func TestArticlesOfTheSavedPages(t *testing.T) {
	for id, c := range map[string]struct{ index, path, page string }{
		"S07": {"/news/press-releases", "/news/press-releases/sb0001", "article_S07_0_0.gz"},
		"S08": {"/press-releases", "/press-releases/2026/some-release", "article_S08_0_0.gz"},
		"S15": {"/", "/some-long-article", "article_S15_0_0.gz"},
		"S22": {"/newsroom", "/blog/release", "fixture_s22_solana-developer-platform.gz"},
		"S28": {"/insights", "/press-room/release", "article_S28_0_0.gz"},
	} {
		t.Run(id, func(t *testing.T) {
			w := newWorld(t)
			w.discover(id, c.index, links(c.path))
			page := body(t, c.page)
			w.site.on(c.path, answer(page))
			w.readArticles()
			detail, err := w.s.SourceParser.Article([]byte(page), id)
			must(t, err)
			found := w.list(`SELECT external_id FROM tank.items WHERE status = 'NEW' AND content_hash IS NOT NULL`, nil)
			item := w.item(found)
			if text := record.Str(detail, "text"); text == "" || *item.Body != text || *item.Title != record.Str(detail, "title") {
				t.Errorf("%+v", item)
			}
			if item.PublishedAt == nil || *item.PublishedPrecision == rows.PrecisionUnknown {
				t.Errorf("no date %v %v", item.PublishedAt, item.PublishedPrecision)
			}
		})
	}
}

func TestPort_empty_200_article_isolated_without_suppressing_valid_sibling(t *testing.T) {
	const second, third = "/press-releases/2026/two", "/press-releases/2026/three"
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1, second, third))
	w.site.on(second, answer(authored("Valid text.")))
	w.site.on(third, status(403))
	w.site.on(release1, answer(authored(" ")))
	w.readArticles()
	same(t, w.list(`SELECT concat_ws(' ', split_part(external_id, '/', 6), status, attempts, outcome, next_attempt_at - @now)
		FROM tank.items ORDER BY external_id`, map[string]any{"now": testkit.Now()}),
		"one NEW 1 ValueError 00:05:00 | three NEW 1 PUBLISHER_HTTP_FAILURE 00:05:00 | two NEW 0 00:00:00")
	reads := w.feed(0).RecentReads
	slices.SortFunc(reads, func(a, b bool) int {
		if a == b {
			return 0
		}
		if a {
			return -1
		}
		return 1
	})
	if !slices.Equal(reads, []bool{true, true, false, false}) {
		t.Error(reads)
	}
}

func TestAnArticleThatNeverOpensEndsWithOneCard(t *testing.T) {
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1))
	id := "https://www.dtcc.com" + release1
	w.exec(`UPDATE tank.items SET attempts = 198, observed_at = observed_at - interval '2 days'`)
	w.readArticles()
	if item := w.item(id); item.Status != rows.ItemNew || *item.Outcome != string(missingArticle) || w.cards.take() != 0 {
		t.Errorf("%+v", item)
	}
	w.clock.Advance(time.Hour)
	w.readArticles()
	if item := w.item(id); item.Status != rows.ItemFailed || w.cards.take() != 1 {
		t.Errorf("%+v", item)
	}
	w.clock.Advance(time.Hour)
	w.site.calls()
	w.readArticles()
	same(t, w.site.calls(), "")
	if lines := w.logs.take("final=true"); len(lines) != 1 {
		t.Error(lines)
	}
}

func TestAnArticleInAFastWindowIsTriedAgainSoon(t *testing.T) {
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1))
	w.exec(`UPDATE tank.feeds SET fast_until = $1`, w.clock.Now().Add(time.Hour))
	w.readArticles()
	id := "https://www.dtcc.com" + release1
	if at := w.item(id).NextAttemptAt; !at.Equal(w.clock.Now().Add(15 * time.Second)) {
		t.Error(at)
	}
	w.site.on(release1, status(503, "Retry-After", "600"))
	w.clock.Advance(15 * time.Second)
	w.readArticles()
	if at := w.item(id).NextAttemptAt; !at.Equal(w.clock.Now().Add(10 * time.Minute)) {
		t.Error(at)
	}
}

func TestAnArticleThatRepeatsAKnownText(t *testing.T) {
	const second = "/press-releases/2026/two"
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1, second))
	for _, path := range []string{release1, second} {
		w.site.on(path, answer(authored("The same text.")))
	}
	w.readArticles()
	same(t, w.list(`SELECT string_agg(status, ' ' ORDER BY status) || ' ' || count(duplicate_of) FROM tank.items`, nil),
		"DUPLICATE NEW 1")
	same(t, w.list(`SELECT status || ' ' || coalesce(relevance::text, '-') FROM tank.items ORDER BY status`, nil), "DUPLICATE - | NEW 1")
	if w.cards.take() != 1 {
		t.Error("a duplicate has an Ops card")
	}
	if lines := w.logs.take("merged as a duplicate"); len(lines) != 1 {
		t.Error(lines)
	}
}

func TestAnArticleTransactionThatFailsIsReadAgain(t *testing.T) {
	w := newWorld(t, releases())
	w.discover("S08", "/press-releases", links(release1))
	w.site.on(release1, answer(authored("Text.")))
	w.cards.refuse(errPlanned)
	w.readArticles()
	id := "https://www.dtcc.com" + release1
	if item := w.item(id); item.ContentHash != nil || item.Attempts != 1 {
		t.Errorf("%+v", item)
	}
	w.cards.refuse(nil)
	w.restart()
	w.clock.Advance(5 * time.Minute)
	w.readArticles()
	if item := w.item(id); item.ContentHash == nil || w.cards.take() != 1 {
		t.Errorf("%+v", item)
	}
}

func TestPort_s09_seen_articles_do_not_refetch_detail(t *testing.T) {
	const detail = "/bapi/composite/v1/public/cms/article/detail/query"
	w := newWorld(t, binanceFeed())
	w.discover("S09", catalog, notices09(1, "abc"))
	written, err := json.Marshal(`{"node":"root","child":[{"node":"text","text":"Body of the notice"}]}`)
	must(t, err)
	w.site.on(detail, answer(`{"success":true,"data":{"body":"","publishDate":1798027200000}}`))
	w.readArticles()
	same(t, *w.item("abc").Outcome, string(emptyArticle))
	w.site.on(detail, answer(`{"success":true,"data":{"body":`+string(written)+`,"publishDate":1798027200000}}`))
	w.clock.Advance(time.Hour)
	w.site.calls()
	w.readArticles()
	same(t, w.site.calls(), detail+"?articleCode=abc")
	if item := w.item("abc"); *item.Body != "Body of the notice" || item.PublishedAt == nil {
		t.Errorf("%+v", item)
	}
	w.poll("S09", 0)
	w.readArticles()
	if calls := w.site.calls(); strings.Contains(calls, detail) {
		t.Error(calls)
	}
}

func TestPort_retained_canonical_404_recovers_only_exact_same_cms_entry(t *testing.T) {
	const (
		canonical = "/us/en/newsroom/introducingukcryptotrading"
		fallback  = "/newsroom/robinhood-launches-crypto-trading-for-uk-investors/"
		id        = "https://robinhood.com" + canonical
	)
	detail := body(t, "fixture_s13_detail.gz")
	start := func(t *testing.T) *world {
		w := newWorld(t)
		w.discover("S13", "/newsroom/", body(t, "fixture_s13_index.gz"))
		w.exec(`UPDATE tank.items SET next_attempt_at = $2 WHERE external_id <> $1`, id, w.clock.Now().Add(24*time.Hour))
		w.site.calls()
		return w
	}
	t.Run("same entry", func(t *testing.T) {
		w := start(t)
		w.site.on(fallback, answer(detail))
		w.readArticles()
		same(t, w.site.calls(), canonical+" "+fallback)
		if item := w.item(id); *item.URL != "https://robinhood.com"+fallback || item.ContentHash == nil {
			t.Errorf("%+v", item)
		}
	})
	t.Run("another entry", func(t *testing.T) {
		w := start(t)
		w.site.on(fallback, answer(strings.ReplaceAll(detail, "59JVkSSAyZoVoQP8zH3Wkn", "different-entry")))
		w.readArticles()
		if item := w.item(id); item.ContentHash != nil || *item.Outcome != "ValueError" {
			t.Errorf("%+v", item)
		}
	})
	t.Run("another address", func(t *testing.T) {
		w := start(t)
		w.exec(`UPDATE tank.items SET meta = jsonb_set(meta, '{cms,slug}', '"../escape"') WHERE external_id = $1`, id)
		w.readArticles()
		same(t, w.site.calls(), canonical)
		same(t, *w.item(id).Outcome, string(missingArticle))
	})
	t.Run("not a 404", func(t *testing.T) {
		w := start(t)
		w.site.on(canonical, status(403))
		w.readArticles()
		same(t, w.site.calls(), strings.TrimSpace(strings.Repeat(canonical+" ", 4)))
		pauses := slices.DeleteFunc(strings.Fields(w.clock.sleeps()), func(pause string) bool { return pause == "1s" })
		same(t, strings.Join(pauses, " "), "2s 4s 8s")
	})
}

func TestARowOfARemovedSourceStillEnds(t *testing.T) {
	w := newWorld(t, releases())
	url := "https://gone.org/article"
	must(t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Insert(ctx, tx, rows.Item{
			ItemID: items.ID("S99", url), SourceID: "S99", ExternalID: url, URL: &url, Feed: ptr("https://gone.org/"),
			Status: rows.ItemNew, ObservedAt: testkit.Now(), NextAttemptAt: testkit.Now(),
		})
		return err
	}))
	w.readArticles()
	if item := w.item(url); item.Attempts != 1 || *item.Outcome != string(missingArticle) {
		t.Errorf("%+v", item)
	}
	w.site.on("/article", func(rw http.ResponseWriter, r *http.Request) {
		answer(`<html><head><title>Old</title></head><body><article><h1>Old</h1><p>Text of it</p></article></body></html>`)(rw, r)
	})
	w.clock.Advance(time.Hour)
	w.readArticles()
	if item := w.item(url); item.ContentHash == nil {
		t.Errorf("%+v", item)
	}
}
