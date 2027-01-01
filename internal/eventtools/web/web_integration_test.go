//go:build integration

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/webpage"
	"github.com/freQuensy23-coder/Tank/internal/websearch"
)

const key = "FAKE-firecrawl-key"

type noCapture struct{}

func (noCapture) Fetch(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return captureapi.FetchResponse{}, fault.Wrap(fault.ReadTimeout, nil, "NO_ANSWER")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func database(t *testing.T, sessions ...string) *store.Store {
	t.Helper()
	s := testkit.Postgres(t)
	must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, id := range sessions {
			if err := eventsdb.Create(ctx, tx, rows.Event{
				EventID: "EVT-" + id, Statement: "statement", Lifecycle: rows.LifecycleOpen,
				KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
			}); err != nil {
				return err
			}
			if err := agentdb.AddSession(ctx, tx, rows.Session{
				SessionID: id, EventID: "EVT-" + id, Status: rows.SessionOpen, OpenedAt: testkit.Now(), LastInputAt: testkit.Now(),
				Model: "model", PromptVersion: "prompt",
			}); err != nil {
				return err
			}
		}
		return nil
	}))
	return s
}

func dispatcher(t *testing.T, s *store.Store, transport http.RoundTripper, log io.Writer) *eventtools.Dispatcher {
	t.Helper()
	plain := testkit.Generation(t)
	files := map[string][]byte{}
	for _, name := range plain.Files("") {
		content, err := plain.Bytes(name)
		must(t, err)
		files[name] = content
	}
	settings := plain.Settings()
	settings.FirecrawlAPIKey = config.Secret(key)
	gen, err := config.NewTestGeneration(settings, files, "test", "test")
	must(t, err)
	timer := testkit.Clock()
	limiter, err := websearch.NewLimiter(timer)
	must(t, err)
	searcher, err := websearch.New(websearch.Deps{Gen: gen, Clock: timer, Limiter: limiter, Transport: transport})
	must(t, err)
	fetcher, err := webpage.New(webpage.Deps{Gen: gen, Clock: timer, Capture: noCapture{}, Transport: transport})
	must(t, err)
	logger := slog.New(redact.NewHandler(log, redact.NewSet(), slog.LevelInfo))
	set, err := New(Deps{Gen: gen, Clock: timer, Searcher: searcher, PageFetcher: fetcher, Log: logger})
	must(t, err)
	d, err := eventtools.New(eventtools.Deps{
		Store: s, Contract: contract(t), Sets: []contracts.ToolSet{set}, Secrets: redact.NewSet(key), Log: logger,
	})
	must(t, err)
	return d
}

func dispatch(t *testing.T, d *eventtools.Dispatcher, sessionID, tool, id, raw string) contracts.ToolResult {
	t.Helper()
	call := contracts.ToolCall{
		Tool: tool, SessionID: sessionID, CallID: id, CalledAt: testkit.Now(), Raw: json.RawMessage(raw),
	}
	got, err := d.Dispatch(testkit.Context(t), call, func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason})
		if err != nil {
			return err
		}
		_, err = agentdb.Append(ctx, tx, rows.Message{
			SessionID: sessionID, Kind: rows.MessageToolResult, CallID: &call.CallID, Tool: &call.Tool, ToolStatus: &r.Status,
			Content: content, CreatedAt: testkit.Now(),
		})
		return err
	})
	if err != nil {
		t.Error(err)
	}
	return got
}

func object(t *testing.T, text string) record.Record {
	t.Helper()
	value, err := record.DecodeRecord([]byte(text))
	must(t, err)
	return value
}

func stored(t *testing.T, s *store.Store) []rows.Item {
	t.Helper()
	ids, err := store.Collect[string](testkit.Context(t), s,
		`SELECT item_id FROM tank.items WHERE source_id = 'WEB' ORDER BY observed_at DESC, item_id COLLATE "C"`, nil)
	must(t, err)
	found := make([]rows.Item, len(ids))
	for i, id := range ids {
		item, err := newsdb.Get(testkit.Context(t), s, id)
		must(t, err)
		found[i] = *item
	}
	return found
}

func serve(t *testing.T, handler http.HandlerFunc) http.RoundTripper {
	t.Helper()
	return testkit.Transport(t, handler)
}

func TestAFetchedPageIsStoredOncePerSession(t *testing.T) {
	s := database(t, "SES-1", "SES-2")
	version := "first"
	d := dispatcher(t, s, serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			w.Header().Set("Location", "/page")
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<title>x</title><p>Launch\x00 "+version+"</p>")
	}), io.Discard)
	got := dispatch(t, d, "SES-1", "fetch_page", "c1", `{"url": "https://e.org/old"}`)
	shown := object(t, got.Text)
	if got.Status != rows.ToolOK || shown["url"] != "https://e.org/page" || shown["title"] != "Fetched page" ||
		shown["evidence_kind"] != "FETCHED_PAGE" || shown["source_class"] != "SECONDARY" ||
		!strings.HasPrefix(record.Str(shown, "text"), "Launch") {
		t.Fatalf("%s %s", got.Status, got.Text)
	}
	list := stored(t, s)
	if len(list) != 1 {
		t.Fatalf("%d rows", len(list))
	}
	item := list[0]
	if item.Status != rows.ItemEvidence || item.SourceID != "WEB" || item.ExternalID != item.ItemID || item.PublishedAt != nil ||
		*item.Feed != "web:page" || *item.SessionID != "SES-1" || !item.ObservedAt.Equal(testkit.Now()) ||
		!item.NextAttemptAt.Equal(testkit.Now()) || item.Meta["evidence_kind"] != "FETCHED_PAGE" ||
		item.Meta["raw_media_type"] != "text/html" || item.ContentHash == nil || strings.Contains(*item.Body, "\x00") {
		t.Fatalf("%+v", item)
	}
	again := dispatch(t, d, "SES-1", "fetch_page", "c2", `{"url": "https://e.org/old"}`)
	if again.Text != got.Text || len(stored(t, s)) != 1 {
		t.Fatalf("the same page became a second item: %s", again.Text)
	}
	dispatch(t, d, "SES-2", "fetch_page", "c1", `{"url": "https://e.org/old"}`)
	version = "second"
	dispatch(t, d, "SES-1", "fetch_page", "c3", `{"url": "https://e.org/old"}`)
	if n := len(stored(t, s)); n != 3 {
		t.Fatalf("%d rows for another session and a changed page", n)
	}
	if item.Meta["requested_url"] != "https://e.org/old" || strings.Contains(got.Text, "/old") {
		t.Fatalf("the address before the redirect: %v %s", item.Meta, got.Text)
	}
	direct := dispatch(t, d, "SES-1", "fetch_page", "c4", `{"url": "https://e.org/page"}`)
	pages := stored(t, s)
	unredirected := slices.ContainsFunc(pages, func(page rows.Item) bool {
		_, known := page.Meta["requested_url"]
		return !known && *page.SessionID == "SES-1"
	})
	if direct.Status != rows.ToolOK || len(pages) != 4 || !unredirected {
		t.Fatalf("%s: %d rows, one of them without a redirect: %v", direct.Status, len(pages), unredirected)
	}
}

func TestAnUnchangedPageSaysThatItWasReadAgain(t *testing.T) {
	s := database(t, "SES-1")
	page := evidence{
		kind: fetchedPage, feed: "web:page", url: "https://e.org/", title: "Fetched page", text: "text",
		original: []byte("text"), mediaType: "text/plain", observedAt: testkit.Now().Add(300 * time.Nanosecond),
	}
	read := func(after time.Duration) string {
		t.Helper()
		var shown record.Record
		again := page
		again.observedAt = page.observedAt.Add(after)
		must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
			shown, err = again.store(ctx, tx, "SES-1")
			return err
		}))
		return fmt.Sprint(shown["observed_at"], " ", shown["checked_at"])
	}
	if got := read(0); got != "2026-12-24T00:00:00Z <nil>" {
		t.Fatal(got)
	}
	if got := read(20 * time.Minute); got != "2026-12-24T00:00:00Z 2026-12-24T00:20:00Z" {
		t.Fatal(got)
	}
}

func TestEqualPagesFetchedAtOnceGiveOneItem(t *testing.T) {
	s := database(t, "SES-1")
	page := evidence{
		kind: fetchedPage, feed: "web:page", url: "https://e.org/", title: "Fetched page", text: "text",
		original: []byte("text"), mediaType: "text/plain", observedAt: testkit.Now(),
	}
	for round := range 30 {
		page.text = strings.Repeat("x", round+1)
		page.original = []byte(page.text)
		var group sync.WaitGroup
		start := make(chan struct{})
		for n := range 8 {
			late := page
			late.observedAt = page.observedAt.Add(time.Duration(n) * time.Second)
			group.Go(func() {
				<-start
				err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
					view, err := late.store(ctx, tx, "SES-1")
					if err == nil && view["text"] != late.text {
						t.Errorf("%v", view)
					}
					return err
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		group.Wait()
		if n := len(stored(t, s)); n != round+1 {
			t.Fatalf("round %d: %d rows", round, n)
		}
	}
}

func TestALongPageIsShortenedOnlyForTheModel(t *testing.T) {
	s := database(t, "SES-1")
	body := strings.Repeat("слово ", 30000)
	d := dispatcher(t, s, serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }), io.Discard)
	got := dispatch(t, d, "SES-1", "fetch_page", "c", `{"url": "https://e.org/"}`)
	shown := object(t, got.Text)
	if len(got.Text) > 40_000 || record.Path(shown, "_truncated", "original_bytes") == nil ||
		!strings.Contains(record.Str(shown, "text"), "more characters stored]") {
		t.Fatalf("%d bytes: %.300s", len(got.Text), got.Text)
	}
	if list := stored(t, s); len(list) != 1 || *list[0].Body != strings.TrimSpace(body) {
		t.Fatal("the stored text was cut")
	}
}

func TestPort_only_a_failed_search_is_stored_and_answered_as_a_failed_call(t *testing.T) {
	for name, c := range map[string]struct {
		status           int
		body             string
		err              error
		attempts         int
		result           rows.ToolStatus
		category, reason string
	}{
		"limited": {429, "", nil, 4, rows.ToolError, "SOURCE_RATE_LIMITED", "Firecrawl rate limited the search (HTTP 429)"},
		"credits": {402, "", nil, 1, rows.ToolError, "SOURCE_ACCESS_DENIED", "Firecrawl credits are exhausted (HTTP 402)"},
		"slow": {
			0, "", fault.Wrap(fault.ReadTimeout, nil, "slow"), 4, rows.ToolError, "SOURCE_TIMEOUT", "Firecrawl search timed out",
		},
		"broken": {500, "", nil, 4, rows.ToolError, "SOURCE_HTTP", "Firecrawl returned HTTP 500"},
		"down":   {0, "", io.ErrUnexpectedEOF, 4, rows.ToolError, "SOURCE_TRANSPORT", "Firecrawl search request failed"},
		"empty":  {200, `{"success": true, "data": {}}`, nil, 1, rows.ToolOK, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := database(t, "SES-1")
			var log bytes.Buffer
			d := dispatcher(t, s, testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
				if c.err != nil {
					return nil, c.err
				}
				return &http.Response{
					StatusCode: c.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(c.body)),
				}, nil
			}), &log)
			got := dispatch(t, d, "SES-1", "web_search", "call", `{"query": "official words"}`)
			shown := object(t, got.Text)
			if got.Status != c.result {
				t.Fatalf("%s %s", got.Status, got.Text)
			}
			if c.result == rows.ToolError {
				if record.Path(shown, "error", "category") != c.category || record.Path(shown, "error", "reason") != c.reason {
					t.Fatal(got.Text)
				}
			} else if record.Path(shown, "search", "error") != "NO_RESULTS" || len(record.List(shown, "items")) != 0 {
				t.Fatal(got.Text)
			}
			if n := strings.Count(log.String(), "Web search attempt"); n != c.attempts {
				t.Fatalf("%d attempts in %s", n, log.String())
			}
			if strings.Contains(log.String(), "official words") || strings.Contains(log.String(), key) {
				t.Fatal("the log has the query or the key")
			}
			if n := len(stored(t, s)); n != 0 {
				t.Fatalf("%d items", n)
			}
		})
	}
}

func TestSearchResultsAreStoredAsEvidence(t *testing.T) {
	s := database(t, "SES-1")
	body := `{"success": true, "creditsUsed": 2, "data": {"web": [
{"title": "Official", "url": "http://e.org/a", "description": "A fact."},
{"title": "Official", "url": "http://e.org/a", "description": "A fact."},
{"title": "", "url": "https://e.org/b", "description": ""}]}}`
	var log bytes.Buffer
	d := dispatcher(t, s, serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }), &log)
	got := dispatch(t, d, "SES-1", "web_search", "call", `{"query": "official"}`)
	shown := object(t, got.Text)
	if got.Status != rows.ToolOK || len(record.List(shown, "items")) != 3 || shown["provider"] != "firecrawl" ||
		shown["billing_basis"] != "FIRECRAWL_CREDITS" || record.PyStr(shown["attempts"]) != "1" {
		t.Fatal(got.Text)
	}
	list := stored(t, s)
	if len(list) != 2 {
		t.Fatalf("%d rows", len(list))
	}
	for _, item := range list {
		if item.Meta["evidence_kind"] != "SEARCH_RESULT" || *item.Feed != "web:search" || item.Status != rows.ItemEvidence ||
			item.Meta["raw_media_type"] != "application/json" {
			t.Fatalf("%+v", item)
		}
	}
	if !strings.Contains(log.String(), "credits=2") {
		t.Fatal(log.String())
	}
}

func TestARefusedResultStoresNothing(t *testing.T) {
	s := database(t, "SES-1")
	body := `{"success": true, "data": {"web": [{"url": "https://e.org/a"}, {"url": "https://e.org/?api_key=x"}]}}`
	d := dispatcher(t, s, serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }), io.Discard)
	got := dispatch(t, d, "SES-1", "web_search", "call", `{"query": "official"}`)
	if got.Status != rows.ToolRefused || got.Reason != "Credential-bearing URLs cannot be stored as evidence" {
		t.Fatalf("%s %s", got.Status, got.Text)
	}
	if n := len(stored(t, s)); n != 0 {
		t.Fatalf("%d items", n)
	}
}

func TestPort_source_failures_have_distinct_categories(t *testing.T) {
	s := database(t, "SES-1")
	d := dispatcher(t, s, serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/limited":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/denied":
			w.WriteHeader(http.StatusUnauthorized)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/slow":
			<-r.Context().Done()
		case "/loop":
			w.Header().Set("Location", "/loop")
			w.WriteHeader(http.StatusFound)
		case "/plain":
			w.Header().Set("Location", "http://e.org/")
			w.WriteHeader(http.StatusFound)
		case "/large":
			_, _ = w.Write(make([]byte, 2*1024*1024+1))
		}
	}), io.Discard)
	for path, want := range map[string]struct {
		status           rows.ToolStatus
		category, reason string
	}{
		"e.org/limited": {rows.ToolError, "SOURCE_RATE_LIMITED", "Source rate-limited the request (HTTP 429); Retry-After 30 s"},
		"e.org/denied":  {rows.ToolError, "SOURCE_ACCESS_DENIED", "Source refused access to the page (HTTP 401)"},
		"e.org/missing": {rows.ToolError, "SOURCE_HTTP", "Source request failed (HTTP 404)"},
		"e.org/slow":    {rows.ToolError, "SOURCE_TIMEOUT", "Source did not answer within the fetch timeout"},
		"www.okx.com/x": {rows.ToolError, "SOURCE_TIMEOUT", "Source did not answer within the fetch timeout"},
		"e.org/loop":    {rows.ToolError, "SOURCE_REDIRECT", "Source redirected too many times"},
		"e.org/plain":   {rows.ToolRefused, "VALIDATION", "Only HTTPS evidence fetches are allowed"},
		"e.org/large":   {rows.ToolRefused, "VALIDATION", "Page exceeds 2 MB"},
	} {
		got := dispatch(t, d, "SES-1", "fetch_page", path, `{"timeout_s": 0.5, "url": "https://`+path+`"}`)
		shown := object(t, got.Text)
		if got.Status != want.status || record.Path(shown, "error", "category") != want.category ||
			record.Path(shown, "error", "reason") != want.reason {
			t.Errorf("%s: %s %s", path, got.Status, got.Text)
		}
	}
	if n := len(stored(t, s)); n != 0 {
		t.Fatalf("%d items", n)
	}
}
