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
