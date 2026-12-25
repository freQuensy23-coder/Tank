package write

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func newSet(t *testing.T) *Set {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Deps{Gen: gen, Identity: names, Clock: testkit.Clock(), IDs: clock.NewSeqIDs()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func TestToolsNamesAndLocks(t *testing.T) {
	var shown []string
	for _, tool := range newSet(t).Tools() {
		shown = append(shown, tool.Name)
	}
	same(t, strings.Join(shown, " "), "report_event merge_into publish_research")
}

func TestFreshnessIsTheAgeOfTheNews(t *testing.T) {
	seen := testkit.Now()
	for _, c := range []struct {
		age       time.Duration
		precision rows.Precision
		known     bool
		want      string
	}{
		{time.Hour, rows.PrecisionExact, false, "FRESH"}, {time.Hour + time.Second, rows.PrecisionExact, false, "NORMAL"},
		{4 * time.Hour, rows.PrecisionExact, false, "NORMAL"}, {5 * time.Hour, rows.PrecisionHour, false, "NORMAL"},
		{8 * time.Hour, rows.PrecisionExact, false, "MEDIUM"}, {24 * time.Hour, rows.PrecisionExact, false, "POOR"},
		{25 * time.Hour, rows.PrecisionDay, false, "FRESH"}, {25 * time.Hour, rows.PrecisionExact, false, "OLD"},
		{0, rows.PrecisionExact, true, "STALE"},
	} {
		at := seen.Add(-c.age)
		if got := freshness(publicTime{at: &at, precision: &c.precision}, seen, c.known); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	same(t, freshness(publicTime{}, seen, false), "FRESH")
}

func TestOnlyATextThatItsLimitStoppedIsCut(t *testing.T) {
	s := newSet(t)
	same(t, []int{s.caps["more"], s.caps["size"], s.caps["class"]}, []int{6000, 700, 0})
	s.caps = map[string]int{"size": 40}
	for given, want := range map[string]string{
		"Short and without an end":                  "Short and without an end",
		"One sentence of forty characters, whole.":  "One sentence of forty characters, whole.",
		"The first sentence here is whole. The se":  "The first sentence here is whole.",
		"A table row of the text [1]\n| a | b | c|": "A table row of the text [1]",
		"It is the whole first point.\n2. Does it ": "It is the whole first point.",
		"No sentence ends anywhere in this long t":  "No sentence ends anywhere in this long t…",
	} {
		report := record.Record{"size": given}
		cut := s.withoutBrokenEnds(report)
		if report["size"] != want || (len(cut) > 0) != (given != want) {
			t.Errorf("%q became %q, cut %v", given, report["size"], cut)
		}
	}
}

func TestAQuoteIsComparedWithoutTheShapeOfItsSpaces(t *testing.T) {
	title, body := "The bank\u00a0 selects", "a  service.\n\nIt starts in May."
	item := rows.Item{Title: &title, Body: &body, Meta: record.Record{
		"quoted": record.Record{"text": "Approved by the board"}, "tags": []any{"hack"},
	}}
	for quote, want := range map[string]bool{
		"selects a service.": true, " a service. It\tstarts in May. ": true, "It starts in June.": false,
		"approved by the board": false, "Approved by the board": true, "hack": true,
	} {
		if says(item, quote) != want {
			t.Errorf("%q: %v", quote, !want)
		}
	}
}

func TestHostIsReadAsPythonReadsIt(t *testing.T) {
	for address, want := range map[string]string{
		"https://BLOG.Uniswap.org:443/x": "blog.uniswap.org", "https://a.org/100%-live": "a.org", "https://a.org:main": "a.org",
		"https://u:p@a.org?x": "a.org", " https://a.\torg#x": "a.org", "//a.org/x": "a.org", "a.org/x": "", "": "",
		"https://[::1]:80/x": "::1",
	} {
		if got := hostOf(address); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
	if !slices.Contains(newSet(t).registry.hosts["S15"], "blog.uniswap.org") {
		t.Fatal("the feeds of S15 have no host")
	}
}
