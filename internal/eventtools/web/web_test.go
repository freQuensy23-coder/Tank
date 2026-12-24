package web

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheFetchTimeOfTheAnalystIsUsed(t *testing.T) {
	for given, want := range map[any]time.Duration{
		nil: 20 * time.Second, 8: 8 * time.Second, 0.5: 500 * time.Millisecond, 20.0: 20 * time.Second, 0: 20 * time.Second,
	} {
		var asked time.Duration
		set := tools(t, Deps{PageFetcher: pages(func(_ string, limit time.Duration) (contracts.Page, error) {
			asked = limit
			return contracts.Page{}, io.EOF
		})})
		_, err := set.fetch(t.Context(), contracts.ToolCall{}, record.Record{"url": "https://e.org", "timeout_s": given})
		if !errors.Is(err, io.EOF) || asked != want {
			t.Errorf("%v gives %s, %v", given, asked, err)
		}
	}
}

func TestSearchFailuresPassThrough(t *testing.T) {
	failure := &contracts.SearchError{Code: "RATE_LIMIT", Category: "SOURCE_RATE_LIMITED", Text: "limited"}
	set := tools(t, Deps{Searcher: searches{err: failure, attempts: 4}})
	if _, err := set.search(t.Context(), contracts.ToolCall{}, record.Record{"query": "q"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestAResultWithCredentialsFailsTheSearch(t *testing.T) {
	good := contracts.SearchResult{Title: "a", URL: "https://e.org/a"}
	for _, bad := range []contracts.SearchResult{
		{URL: "https://user:pw@e.org/"}, {URL: "https://e.org/?api_key=x"}, {URL: "http://e.org/?access_token=x"},
	} {
		set := tools(t, Deps{Searcher: searches{results: []contracts.SearchResult{good, bad}, attempts: 1}})
		_, err := set.search(t.Context(), contracts.ToolCall{}, record.Record{"query": "q"})
		if fault.KindOf(err) != "ValueError" || err.Error() != "Credential-bearing URLs cannot be stored as evidence" {
			t.Errorf("%s: %v", bad.URL, err)
		}
	}
}

func TestTheLogOfASearchHasNoQuery(t *testing.T) {
	var out bytes.Buffer
	set := tools(t, Deps{
		Log: slog.New(redact.NewHandler(&out, redact.NewSet(), slog.LevelInfo)), Searcher: searches{attempts: 2},
	})
	credits := 2
	call := contracts.ToolCall{SessionID: session}
	set.report(t.Context(), call, contracts.SearchAttempt{
		Number: 1, Status: 429, Error: "RATE_LIMIT", Took: 1500 * time.Millisecond,
	})
	set.report(t.Context(), call, contracts.SearchAttempt{Number: 2, Status: 200, Credits: &credits})
	if _, err := set.search(t.Context(), call, record.Record{"query": "private question"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"attempt=1 status=429 took_ms=1500 error=RATE_LIMIT", "attempt=2 status=200 took_ms=0 credits=2", "session=SES-1",
		"provider=firecrawl",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "private question") {
		t.Error("the query is in the log")
	}
}

func TestHandleNeedsPreparedEvidence(t *testing.T) {
	set := tools(t, Deps{})
	for _, tool := range set.Tools() {
		if !tool.Fit || tool.Prepare == nil || tool.Lock != contracts.NoLock {
			t.Errorf("%s is registered wrongly", tool.Name)
		}
		if _, err := tool.Handle(t.Context(), nil, contracts.ToolCall{}, nil, nil); err == nil {
			t.Errorf("%s stored nothing without an error", tool.Name)
		}
	}
	if _, err := New(Deps{Gen: testkit.Generation(t)}); err == nil {
		t.Error("an incomplete set was built")
	}
}
