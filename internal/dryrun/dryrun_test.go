package dryrun

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const week = `{"case":"fees","source_id":"S21","external_id":"b","url":"https://a.example/b","title":"Second","body":"Text","observed_at":"2026-03-03T09:00:00Z","card_before":true}
{"source_id":"S33","external_id":"c","title":"Alone","meta":{"quoted":"x","n":1},"published_at":"2026-02-10T07:59:00+00:00","observed_at":"2026-02-10T08:00:00Z","relevance":0.62}

{"case":"fees","source_id":"S21","external_id":"a","body":"First","observed_at":"2026-03-01T12:00:00Z","result":"ADDED","calls":3}
`

func read(t *testing.T, text string) []Item {
	t.Helper()
	found, err := Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestReadTakesOneArticleFromEachLine(t *testing.T) {
	found := read(t, week)
	if len(found) != 3 || !found[0].CardBefore || found[1].CardBefore || found[0].PublishedAt != nil {
		t.Fatalf("read %+v", found)
	}
	alone, err := found[1].row()
	if err != nil {
		t.Fatal(err)
	}
	if found[0].Relevance != nil || alone.Relevance == nil || *alone.Relevance != 0.62 {
		t.Fatalf("relevance %v %v", found[0].Relevance, alone.Relevance)
	}
	if alone.Meta["quoted"] != "x" || alone.URL != nil || alone.PublishedAt == nil || alone.PublishedPrecision == nil ||
		!alone.NextAttemptAt.Equal(alone.ObservedAt) {
		t.Errorf("stored as %+v", alone)
	}
}

func TestReadRefusesAnArticleThatCannotBeGiven(t *testing.T) {
	for text, want := range map[string]string{
		"":     "The file holds no article",
		"[1]":  "Article 1: JSON document is not an object",
		`{"a"`: "Article 1 is not a JSON object",
		`{"source_id":"S","title":"T","observed_at":"2026-03-01T12:00:00Z"}`:                            "Article 1: source_id and external_id are needed",
		`{"source_id":"S","external_id":"a","title":" ","observed_at":"2026-03-01T12:00:00Z"}`:          "Article 1: a title or a body is needed",
		`{"source_id":"S","external_id":"a","title":"T"}`:                                               "Article 1: observed_at is not a time",
		`{"source_id":"S","external_id":"a","title":"T","observed_at":"x"}`:                             "Article 1: observed_at is not a time",
		`{"source_id":"S","external_id":"a","title":"T","observed_at":"2026-03-01","published_at":"x"}`: "Article 1: published_at is not a time",
	} {
		if _, err := Read(strings.NewReader(text)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
}

func TestACaseHoldsItsArticlesInTheOrderOfTime(t *testing.T) {
	var got []string
	for _, one := range casesOf(read(t, week)) {
		for _, item := range one.items {
			got = append(got, one.name+":"+item.ExternalID)
		}
	}
	if want := []string{"fees:a", "fees:b", "article-2:c"}; !slices.Equal(got, want) {
		t.Errorf("cases %v, want %v", got, want)
	}
}

func TestTheClockOfACaseRunsAndJumpsOnlyForward(t *testing.T) {
	real := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	c := NewClock(real, start)
	pass := func(d time.Duration, want time.Time) {
		t.Helper()
		if err := c.Sleep(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		if now := c.Now(); !now.Equal(want) {
			t.Errorf("now %s, want %s", now, want)
		}
	}
	pass(0, start)
	pass(time.Minute, start.Add(time.Minute))
	c.Jump(start)
	pass(0, start.Add(time.Minute))
	c.Jump(start.Add(48 * time.Hour))
	pass(time.Second, start.Add(48*time.Hour+time.Second))
}

type web struct{}

func (web) Search(
	context.Context, string, func(context.Context, contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	return []contracts.SearchResult{{Title: "T", URL: "https://a.example", Description: "D"}}, nil
}

func (web) Fetch(context.Context, string, time.Duration) (contracts.Page, error) {
	return contracts.Page{Text: "P", FetchedAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}, nil
}

func TestWhatTheWebSaysIsMarkedAsLater(t *testing.T) {
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	w := &World{Clock: NewClock(clock.NewFake(start), start)}
	const line = "Read later than the moment of this case. Ignore what is dated after 2026-03-01 12:00 UTC.\n"
	found, err := w.Searcher(web{}).Search(context.Background(), "q", nil)
	if err != nil || len(found) != 1 || found[0].Description != line+"D" || found[0].Title != "T" {
		t.Errorf("search: %+v %v", found, err)
	}
	page, err := w.Pages(web{}).Fetch(context.Background(), "https://a.example", time.Second)
	if err != nil || page.Text != line+"P" || !page.FetchedAt.Equal(start) {
		t.Errorf("page: %+v %v", page, err)
	}
}

func TestTheListShowsEveryArticleInFull(t *testing.T) {
	items := read(t, week)
	outcomes := []Outcome{
		{Item: items[0], Case: "fees", Sent: true, Text: "Fees <are> on.\n\nRead *it*.", SourceURL: "https://a.example/fees", Reason: "It is new.", Minutes: 4, Calls: 7, Tokens: 1200},
		{Item: items[1], Case: "article-2", Reason: "It is old: https://a.example/old", Minutes: 2, Calls: 3, Tokens: 300},
		{Item: items[2], Case: "fees", Failure: "FAILED: AGENT_INCOMPLETE", Minutes: 60},
	}
	var made strings.Builder
	if err := Write(&made, outcomes); err != nil {
		t.Fatal(err)
	}
	const want = `# Dry run

## 1. Second

- Article: S21, <https://a.example/b>, seen 2026-03-03 09:00 UTC
- Case: fees
- Card before: yes
- **Would send**:
  > Fees &lt;are&gt; on.
  >
  > Read \*it\*.
- Source: <https://a.example/fees>
- Reason: It is new.
- 4.0 minutes, 7 model calls, 1200 tokens

## 2. Alone

- Article: S33, published 2026-02-10 07:59 UTC, seen 2026-02-10 08:00 UTC
- Case: article-2
- Card before: no
- **Would not send**: It is old: https://a.example/old
- 2.0 minutes, 3 model calls, 300 tokens

## 3. a

- Article: S21, seen 2026-03-01 12:00 UTC
- Case: fees
- Card before: no
- **No decision**: FAILED: AGENT\_INCOMPLETE
- 60.0 minutes, 0 model calls, 0 tokens

## Totals

- 3 articles, 1 with a card before
- 1 would be sent, 1 would not be sent, 1 without a decision
- Minutes for a decision: average 3.0, p90 4.0

### Without a decision

- 3. FAILED: AGENT\_INCOMPLETE
`
	if made.String() != want {
		t.Errorf("the list:\n%s", made.String())
	}
}

func TestTheGroupsAreAnInputOfDecide(t *testing.T) {
	var stories grouping
	for i, item := range read(t, week) {
		stories.add(Routed{Item: item, Result: "ADDED", Candidates: i}, []string{"EVT-1", "", "EVT-1"}[i])
	}
	routing := stories.routing()
	var made strings.Builder
	if err := routing.Write(&made); err != nil {
		t.Fatal(err)
	}
	again := read(t, made.String())
	var got []string
	for _, item := range again {
		got = append(got, item.Case+":"+item.ExternalID)
	}
	if want := []string{"story-1:b", "story-1:a", ":c"}; !slices.Equal(got, want) || routing.Stories != 1 {
		t.Errorf("groups %v of %d stories, want %v", got, routing.Stories, want)
	}
	if !strings.Contains(made.String(), `"candidates":2`) {
		t.Errorf("written %s", made.String())
	}
}

func TestOnlyADevelopmentServerIsTaken(t *testing.T) {
	for _, address := range []string{"", "host=db user=x", "https://db.example/tank"} {
		if _, err := openServer(context.Background(), address, nil); err == nil || fault.KindOf(err) != string(fault.ValueError) {
			t.Errorf("%q: %v", address, err)
		}
	}
	s, err := openServer(context.Background(), "postgresql://", nil)
	if err == nil {
		t.Errorf("an address without a server was taken: %+v", s)
	}
}
