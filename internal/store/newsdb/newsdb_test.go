package newsdb

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestFeedKey(t *testing.T) {
	for _, c := range []struct {
		entry record.Record
		want  string
	}{
		{record.Record{"url": "https://e.org/rss"}, "https://e.org/rss"},
		{record.Record{"url": "https://e.org/rss", "key": "actor"}, "actor"},
		{record.Record{"url": "https://e.org/rss", "key": nil}, "https://e.org/rss"},
	} {
		if got, err := FeedKey(c.entry); err != nil || got != c.want {
			t.Errorf("%v: %q %v", c.entry, got, err)
		}
	}
	for _, entry := range []record.Record{nil, {"url": " "}, {"url": 5}} {
		if got, err := FeedKey(entry); err == nil {
			t.Errorf("%v gave %q", entry, got)
		}
	}
}

func TestUnknownStageIsRefused(t *testing.T) {
	if _, err := Stage(9).condition(); err == nil {
		t.Fatal("no error")
	}
}

func TestEveryConfiguredFeedHasItsOwnKey(t *testing.T) {
	config, err := testkit.Generation(t).YAML("sources")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, value := range record.List(config, "sources") {
		source := value.(record.Record)
		for _, entry := range record.List(source, "feeds") {
			key, err := FeedKey(entry.(record.Record))
			if err != nil {
				t.Fatal(err)
			}
			full := record.Str(source, "source_id") + " " + key
			if seen[full] {
				t.Errorf("%s is used twice", full)
			}
			seen[full] = true
		}
	}
	if len(seen) == 0 {
		t.Fatal("no feeds")
	}
}
