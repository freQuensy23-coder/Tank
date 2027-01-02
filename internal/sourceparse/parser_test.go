package sourceparse_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestAnEmptyFeedIsNotAFeed(t *testing.T) {
	for _, payload := range []string{"", " ", "\ufeff"} {
		_, err := newParser(t).Feeds([]byte(payload), "S01", record.Record{"url": "https://example.org/rss"})
		if fault.KindOf(err) != "ValueError" || err.Error() != "Invalid feed: no RSS or Atom document" {
			t.Errorf("%q: %v", payload, err)
		}
	}
}

func TestAPageWithInvalidBytesIsRead(t *testing.T) {
	article, err := newParser(t).Article([]byte("<h1>a\xffb</h1><article>c\xe2\x82d</article>"), "S20")
	if err != nil {
		t.Fatal(err)
	}
	if article["title"] != "ab" || article["text"] != "cd" {
		t.Errorf("article = %v", article)
	}
}

func TestASnapshotIsNotChangedByTheComparison(t *testing.T) {
	entry := func(status string) record.Record {
		return record.Record{"status": status, "base": "A", "status_flags": record.Record{"post_only": true}}
	}
	old := record.Record{"status": "online", "base": "A"}
	previous := record.Record{"A-B": old}
	feed := record.Record{"venue": "coinbase", "market_type": "SPOT", "url": "https://example.org"}
	changed, _, err := newParser(t).InstrumentChanges(
		record.Record{"A-B": entry("online")}, previous, feed, nil, nil, "2026-10-16T12:00:00Z")
	if err != nil || len(changed) != 0 {
		t.Errorf("changes = %v, %v", changed, err)
	}
	if len(old) != 2 {
		t.Errorf("the previous snapshot became %v", old)
	}
}

func TestADeepDocumentIsRead(t *testing.T) {
	deep := strings.Repeat("<div>", 20000) + "end" + strings.Repeat("</div>", 20000)
	if text := newParser(t).Text([]byte(deep)); text != "end" {
		t.Errorf("text = %q", text[:min(len(text), 100)])
	}
}

func TestPort_sec_filing_identity_boundaries(t *testing.T) {
	registry, err := testkit.Generation(t).YAML("registry")
	if err != nil {
		t.Fatal(err)
	}
	filings := sourceparse.NewFilingMatcher(registry)
	for _, c := range []struct {
		title, text string
		want        bool
	}{
		{"Linear Manufacturing S-1", "Filed with SEC", false},
		{"Quantitative Research company", "Near the registered office", false},
		{"Uniswap protocol filing", "", true},
		{"Bitcoin Trust ETF", "", true},
		{"Digital Asset Trust", "", true},
	} {
		if got := filings.Matches(record.Record{"title": c.title, "text": c.text}); got != c.want {
			t.Errorf("%q matches = %v", c.title, got)
		}
	}
}

func TestAEMPageListExtractsHTMLUnescapedJSONLinksAndDates(t *testing.T) {
	payload := []byte(`
{&#34;pageLimit&#34;:&#34;10&#34;,&#34;pageList&#34;:[
  {&#34;date&#34;:&#34;December 02, 2026&#34;,&#34;path&#34;:&#34;/content/bnymellon/global/en/about-us/newsroom/press-release/bny-digital-custody-2026&#34;,&#34;title&#34;:&#34;BNY Launches Digital Custody &amp; Settlement&#34;},
  {&#34;date&#34;:&#34;October 27, 2026&#34;,&#34;path&#34;:&#34;/content/bnymellon/global/en/about-us/newsroom/other/ignored-item&#34;,&#34;title&#34;:&#34;Ignored&#34;}
]}`)
	feed := record.Record{
		"url":                       "https://www.bny.com/content/bnymellon/global/en/about-us/newsroom/press-release/jcr:content/root/generalcontainer/res01/pagelistcomponent.data.html",
		"article_pattern":           `/corporate/global/en/about-us/newsroom/press-release/[a-z0-9-]+\.html`,
		"aem_pagelist_path_replace": []any{"/content/bnymellon/", "/corporate/"},
	}
	rows, err := newParser(t).ArticleLinks(payload, feed)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows: %+v", len(rows), rows)
	}
	wantURL := "https://www.bny.com/corporate/global/en/about-us/newsroom/press-release/bny-digital-custody-2026.html"
	if rows[0]["url"] != wantURL || rows[0]["external_id"] != wantURL ||
		rows[0]["title"] != "BNY Launches Digital Custody & Settlement" ||
		rows[0]["published_at"] != "2026-12-02T00:00:00Z" ||
		rows[0]["published_at_precision"] != "BUCKET(1d)" {
		t.Fatalf("unexpected row: %+v", rows[0])
	}
	if _, err := newParser(t).ArticleLinks([]byte(`not json`), feed); fault.KindOf(err) != "ValueError" {
		t.Fatalf("expected ValueError on invalid JSON, got %v", err)
	}
}

func TestAnchorageAndPaxosArticlePatternsMatchLivePaths(t *testing.T) {
	p := newParser(t)
	anchorageHTML := []byte(`<a href="/insights/post-quantum-signing-inside-hsm">PQ</a><a href="/press-room/tether-investment">Tether</a>`)
	rows, err := p.ArticleLinks(anchorageHTML, record.Record{
		"url":             "https://www.anchorage.com/insights",
		"article_pattern": `^/(?:insights|press-room)/[a-z0-9-]+$`,
	})
	if err != nil || len(rows) != 2 {
		t.Fatalf("anchorage rows=%+v err=%v", rows, err)
	}
	paxosHTML := []byte(`<a href="./blog/paxg-launches-on-base">PAXG</a>`)
	rows, err = p.ArticleLinks(paxosHTML, record.Record{
		"url":             "https://www.paxos.com/blog",
		"article_pattern": `^/blog/[a-z0-9-]+$`,
	})
	if err != nil || len(rows) != 1 || rows[0]["url"] != "https://www.paxos.com/blog/paxg-launches-on-base" {
		t.Fatalf("paxos rows=%+v err=%v", rows, err)
	}
}
