package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	key       = "FAKE-firecrawl-key"
	userAgent = "TankV0/search-test (offline fixture)"
	row       = `{"title": "Official announcement", "url": "https://example.test/official", "description": "A fact."}`
)

func official() contracts.SearchResult {
	return contracts.SearchResult{
		Title: "Official announcement", URL: "https://example.test/official", Description: "A fact.",
	}
}

func generation(t *testing.T, apiKey string) *config.Generation {
	t.Helper()
	gen, err := config.NewTestGeneration(config.Settings{
		FirecrawlAPIKey: config.Secret(apiKey), UserAgent: userAgent,
	}, nil, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

func limiter(t *testing.T, c clock.Clock) *Limiter {
	t.Helper()
	l, err := NewLimiter(c)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func service(t *testing.T, transport http.RoundTripper) (*Service, *clock.Fake) {
	t.Helper()
	timer := testkit.Clock()
	s, err := New(Deps{Gen: generation(t, key), Clock: timer, Limiter: limiter(t, timer), Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return s, timer
}

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func found(rows ...string) string {
	return `{"success": true, "data": {"web": [` + strings.Join(rows, ",") + `]}, "creditsUsed": 2}`
}

type journal struct {
	mu   sync.Mutex
	list []contracts.SearchAttempt
}

func (j *journal) add(_ context.Context, a contracts.SearchAttempt) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.list = append(j.list, a)
}

func (j *journal) numbers() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	var parts []string
	for _, a := range j.list {
		credits := "none"
		if a.Credits != nil {
			credits = record.PyStr(*a.Credits)
		}
		parts = append(parts, record.PyStr(a.Number)+":"+credits)
	}
	return strings.Join(parts, " ")
}

func searchError(t *testing.T, err error) *contracts.SearchError {
	t.Helper()
	var failure *contracts.SearchError
	if !errors.As(err, &failure) {
		t.Fatalf("%T %v is not a search error", err, err)
	}
	return failure
}

func TestParity_search_answer(t *testing.T) {
	golden.Run(t, "testdata/golden/answers.jsonl.gz", map[string]func(golden.Case) (any, error){
		"search_answer": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			status, err := args[0].(json.Number).Int64()
			if err != nil {
				return nil, err
			}
			problem := statusError(int(status))
			var answer answer
			if problem == nil {
				answer, problem = parse(args[1].([]byte))
			}
			if problem != nil {
				return record.Record{
					"code": problem.Code, "text": problem.Text, "retry": problem.CanRetry, "category": problem.Category,
				}, nil
			}
			results := []any{}
			for _, r := range answer.results {
				results = append(results, record.Record{"title": r.Title, "href": r.URL, "body": r.Description})
			}
			var credits any
			if answer.credits != nil {
				credits = *answer.credits
			}
			return record.Record{"results": results, "credits": credits}, nil
		},
	}, golden.CompareOptions{})
}

func TestPort_search_sends_one_authorized_request_and_maps_results(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://forbidden.test:1")
	var requests []string
	s, _ := service(t, testkit.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, strings.Join([]string{
			r.Method, r.Host + r.URL.String(), r.Header.Get("Authorization"), r.Header.Get("User-Agent"),
			r.Header.Get("Content-Type"), string(body),
		}, "|"))
		_, _ = io.WriteString(w, found(row, `{"title": "No link", "url": " "}`, `{"url": "https://example.test/bare"}`))
	})))
	var attempts journal
	results, err := s.Search(testkit.Context(t), "official <announcement>", attempts.add)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(results, []contracts.SearchResult{official(), {URL: "https://example.test/bare"}}) {
		t.Fatalf("%+v", results)
	}
	if got := attempts.numbers(); got != "1:2" {
		t.Fatal(got)
	}
	want := "POST|api.firecrawl.dev/v2/search|Bearer " + key + "|" + userAgent +
		`|application/json|{"query": "official <announcement>", "limit": 10, "timeout": 30000}`
	if len(requests) != 1 || requests[0] != want {
		t.Fatalf("%q", requests)
	}
}

func TestPort_transient_failures_retry_after_5_15_45_seconds(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		err    error
		code   string
	}{
		"429":     {429, nil, "RATE_LIMIT"},
		"408":     {408, nil, "TIMEOUT"},
		"503":     {503, nil, "HTTP_ERROR"},
		"slow":    {0, fault.Wrap(fault.ReadTimeout, nil, "slow"), "TIMEOUT"},
		"down":    {0, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("down")}, "REQUEST_FAILED"},
		"garbled": {0, io.ErrUnexpectedEOF, "REQUEST_FAILED"},
	} {
		t.Run(name, func(t *testing.T) {
			var (
				starts []time.Duration
				timer  *clock.Fake
				s      *Service
			)
			s, timer = service(t, testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
				starts = append(starts, timer.Mono())
				if c.err != nil {
					return nil, c.err
				}
				return reply(c.status, ""), nil
			}))
			var attempts journal
			_, err := s.Search(testkit.Context(t), "official", attempts.add)
			failure := searchError(t, err)
			if failure.Code != c.code || failure.Attempts != 4 || !failure.CanRetry {
				t.Fatalf("%+v", failure)
			}
			if !slices.Equal(starts, []time.Duration{0, 12 * time.Second, 27 * time.Second, 72 * time.Second}) {
				t.Fatal(starts)
			}
			if got := attempts.numbers(); got != "1:none 2:none 3:none 4:none" {
				t.Fatal(got)
			}
			if attempts.list[0].Error != c.code || attempts.list[0].Status != c.status {
				t.Fatalf("%+v", attempts.list[0])
			}
		})
	}
}

func TestPort_permanent_failures_return_once_without_leaking_the_key(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		code   string
	}{
		"credits":  {402, `{"error": "Insufficient credits for ` + key + `"}`, "CREDITS_EXHAUSTED"},
		"401":      {401, "", "KEY_REFUSED"},
		"403":      {403, "", "KEY_REFUSED"},
		"400":      {400, "", "HTTP_ERROR"},
		"redirect": {302, "", "HTTP_ERROR"},
		"html":     {200, "<html>", "SEARCH_FAILED"},
		"empty":    {200, `{"success": true, "data": {}}`, "NO_RESULTS"},
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			s, timer := service(t, testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				answer := reply(c.status, c.body)
				answer.Header.Set("Location", "https://forbidden.test")
				answer.Request = r
				return answer, nil
			}))
			_, err := s.Search(testkit.Context(t), "a fact", nil)
			failure := searchError(t, err)
			if failure.Code != c.code || failure.Attempts != 1 || requests != 1 || timer.Mono() != 0 {
				t.Fatalf("%+v after %d requests and %s", failure, requests, timer.Mono())
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "a fact") {
				t.Fatal(err)
			}
		})
	}
}

func TestPort_search_recovers_after_a_transient_failure(t *testing.T) {
	replies := []*http.Response{reply(429, ""), reply(200, found(row))}
	s, _ := service(t, testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		next := replies[0]
		replies = replies[1:]
		return next, nil
	}))
	var attempts journal
	results, err := s.Search(testkit.Context(t), "official", attempts.add)
	if err != nil || !slices.Equal(results, []contracts.SearchResult{official()}) {
		t.Fatalf("%+v %v", results, err)
	}
	if got := attempts.numbers(); got != "1:none 2:2" {
		t.Fatal(got)
	}
}

func forbidden(t *testing.T) http.RoundTripper {
	return testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("request sent")
		return nil, io.EOF
	})
}

func TestPort_missing_key_and_empty_query_make_no_request(t *testing.T) {
	timer := testkit.Clock()
	s, err := New(Deps{Gen: generation(t, " "), Clock: timer, Limiter: limiter(t, timer), Transport: forbidden(t)})
	if err != nil {
		t.Fatal(err)
	}
	var attempts journal
	_, err = s.Search(testkit.Context(t), "official", attempts.add)
	if failure := searchError(t, err); failure.Code != "NOT_CONFIGURED" || failure.Category != "TOOL_EXECUTION" ||
		failure.Text != "FIRECRAWL_API_KEY is not set; web search is unavailable" {
		t.Fatalf("%+v", failure)
	}
	for _, query := range []string{"", " \u2003\n"} {
		_, err = s.Search(testkit.Context(t), query, attempts.add)
		if fault.KindOf(err) != "ValueError" || err.Error() != "Search query must not be empty" {
			t.Fatal(err)
		}
	}
	if len(attempts.list) != 0 {
		t.Fatalf("%+v", attempts.list)
	}
}

func TestPort_process_limiter_spaces_concurrent_searches_of_all_generations(t *testing.T) {
	timer := testkit.Clock()
	shared := limiter(t, timer)
	var (
		mu     sync.Mutex
		starts []time.Duration
		group  sync.WaitGroup
	)
	for range 3 {
		s, err := New(Deps{
			Gen: generation(t, key), Clock: timer, Limiter: shared,
			Transport: testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				starts = append(starts, timer.Mono())
				return reply(200, found(row)), nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		group.Go(func() {
			if _, err := s.Search(testkit.Context(t), "official", nil); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if !slices.Equal(starts, []time.Duration{0, 12 * time.Second, 24 * time.Second}) {
		t.Fatal(starts)
	}
}

func TestPort_retries_and_other_searches_share_the_limiter(t *testing.T) {
	var (
		mu     sync.Mutex
		starts []time.Duration
		failed bool
		timer  *clock.Fake
		s      *Service
		group  sync.WaitGroup
	)
	s, timer = service(t, testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		starts = append(starts, timer.Mono())
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "retry") && !failed {
			failed = true
			return reply(429, ""), nil
		}
		return reply(200, found(row)), nil
	}))
	for _, query := range []string{"retry", "other"} {
		group.Go(func() {
			if _, err := s.Search(testkit.Context(t), query, nil); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if len(starts) != 3 || starts[1]-starts[0] < requestSpacing || starts[2]-starts[1] < requestSpacing {
		t.Fatal(starts)
	}
}

func TestPort_cancelled_request_is_counted_and_frees_the_slot(t *testing.T) {
	entered := make(chan struct{})
	s, _ := service(t, testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "slow") {
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return reply(200, found(row)), nil
	}))
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	var attempts journal
	done := make(chan error, 1)
	go func() {
		_, err := s.Search(ctx, "slow", attempts.add)
		done <- err
	}()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := attempts.numbers(); got != "1:none" {
		t.Fatal(got)
	}
	results, err := s.Search(testkit.Context(t), "next", nil)
	if err != nil || !slices.Equal(results, []contracts.SearchResult{official()}) {
		t.Fatalf("%+v %v", results, err)
	}
}

func TestPort_cancel_before_the_request_counts_no_attempt(t *testing.T) {
	s, _ := service(t, forbidden(t))
	s.limiter.slot <- struct{}{}
	ctx, cancel := context.WithCancel(testkit.Context(t))
	var attempts journal
	done := make(chan error, 1)
	go func() {
		_, err := s.Search(ctx, "official", attempts.add)
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(attempts.list) != 0 {
		t.Fatalf("%+v", attempts.list)
	}
}

func TestTheClientStopsWaitingForFirecrawl(t *testing.T) {
	s, _ := service(t, testkit.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})))
	s.timeout = 50 * time.Millisecond
	_, err := s.Search(testkit.Context(t), "official", nil)
	if failure := searchError(t, err); failure.Code != "TIMEOUT" || failure.Text != "Firecrawl search timed out" ||
		failure.Category != "SOURCE_TIMEOUT" || failure.Attempts != 4 {
		t.Fatalf("%+v", failure)
	}
	if clientTimeout != 35*time.Second {
		t.Fatal(clientTimeout)
	}
}

func TestNewNeedsTheLimiterOfTheProcess(t *testing.T) {
	if _, err := New(Deps{Gen: generation(t, key), Clock: testkit.Clock()}); err == nil {
		t.Fatal("a service without a limiter was built")
	}
	if _, err := NewLimiter(nil); err == nil {
		t.Fatal("a limiter without a clock was built")
	}
}
