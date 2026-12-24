package sources

import (
	"context"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type capture struct{ *Service }

func (c capture) Fetch(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	resp, body, err := c.direct(ctx, request{method: r.Method, url: r.URL, headers: r.Headers}, r.Body)
	if err != nil {
		return captureapi.FetchResponse{}, err
	}
	answer := captureapi.FetchResponse{
		StatusCode: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), FetchedAt: c.Clock.Now(), BodyB64: body,
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		pause, _ := httpx.RetryAfter(resp.Header, c.Clock.Now())
		return captureapi.FetchResponse{}, &contracts.RateLimitedError{Text: "tank-capture fetch: RATE_LIMITED", After: pause}
	}
	return answer, nil
}

func (capture) Repair(context.Context, string, time.Time, time.Time, time.Duration) (map[string]captureapi.Repaired, error) {
	return nil, nil
}

func (capture) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, false }

type posts struct {
	scan  contracts.XScan
	err   error
	calls int
	given map[string]string
	asked []string
}

func (p *posts) Posts(_ context.Context, _ string, accounts []string, cursors map[string]string) (contracts.XScan, error) {
	p.calls, p.asked, p.given = p.calls+1, accounts, cursors
	return p.scan, p.err
}

func (*posts) Check(context.Context, bool) ([]record.Record, error) {
	return []record.Record{{"handle": "a", "exists": true}}, nil
}
