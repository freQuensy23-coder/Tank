package websearch

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	Provider      = "firecrawl"
	CodeNoResults = "NO_RESULTS"

	searchURL     = "https://api.firecrawl.dev/v2/search"
	maxResults    = 10
	serverTimeout = 30 * time.Second
	clientTimeout = 35 * time.Second
)

type Deps struct {
	Gen       *config.Generation
	Clock     clock.Clock
	Limiter   *Limiter
	Transport http.RoundTripper
}

type Service struct {
	key     string
	agent   string
	client  *http.Client
	clock   clock.Clock
	limiter *Limiter
	timeout time.Duration
}

var _ contracts.Searcher = (*Service)(nil)

func New(d Deps) (*Service, error) {
	if d.Gen == nil || d.Clock == nil || d.Limiter == nil {
		return nil, fault.Config("Web search needs a configuration, a clock and the limiter of the process")
	}
	settings := d.Gen.Settings()
	return &Service{
		key: pytext.Strip(settings.FirecrawlAPIKey.Reveal()), agent: settings.UserAgent,
		client: httpx.NewClient(httpx.Options{
			Connect: clientTimeout, ResponseHeader: clientTimeout, Read: clientTimeout, HTTP1Only: true,
			Transport: d.Transport,
		}),
		clock: d.Clock, limiter: d.Limiter, timeout: clientTimeout,
	}, nil
}

func retryDelays() []time.Duration {
	return []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}
}

func (s *Service) Search(
	ctx context.Context, query string, onAttempt func(ctx context.Context, a contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	if pytext.Strip(query) == "" {
		return nil, fault.Value("Search query must not be empty")
	}
	if s.key == "" {
		return nil, failed(codeNotConfigured, "FIRECRAWL_API_KEY is not set; web search is unavailable", false)
	}
	delays := retryDelays()
	for number := 1; ; number++ {
		var (
			found   answer
			attempt = contracts.SearchAttempt{Number: number}
			problem *contracts.SearchError
		)
		err := s.limiter.run(ctx, func() {
			started := s.clock.Mono()
			found, attempt.Status, problem = s.request(ctx, query)
			attempt.Took = s.clock.Mono() - started
		})
		if err != nil {
			return nil, err
		}
		attempt.Credits = found.credits
		if problem != nil {
			attempt.Error = problem.Code
		}
		if onAttempt != nil {
			onAttempt(context.WithoutCancel(ctx), attempt)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if problem == nil && len(found.results) == 0 {
			problem = failed(CodeNoResults, "Firecrawl returned no search results", false)
		}
		if problem == nil {
			return found.results, nil
		}
		problem.Attempts = number
		if !problem.CanRetry || number > len(delays) {
			return nil, problem
		}
		if err := s.clock.Sleep(ctx, delays[number-1]); err != nil {
			return nil, err
		}
	}
}

func (s *Service) request(ctx context.Context, query string) (answer, int, *contracts.SearchError) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	status, body, err := s.post(ctx, query)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || httpx.IsTimeout(err) {
			return answer{}, 0, failed(codeTimeout, "Firecrawl search timed out", true)
		}
		return answer{}, 0, failed(codeRequestFailed, "Firecrawl search request failed", true)
	}
	if problem := statusError(status); problem != nil {
		return answer{}, status, problem
	}
	found, problem := parse(body)
	return found, status, problem
}

func (s *Service) post(ctx context.Context, query string) (status int, body []byte, err error) {
	asked, err := record.Dumps(record.Object{}.Set("query", query).Set("limit", maxResults).
		Set("timeout", serverTimeout.Milliseconds()), record.Style{})
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, searchURL, bytes.NewReader(asked))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.agent)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	body, err = httpx.ReadLimited(resp, math.MaxInt64)
	return resp.StatusCode, body, err
}
