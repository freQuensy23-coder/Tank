package rest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
)

func TestFetchWithManualRedirectsReturnsTheRedirect(t *testing.T) {
	c, ex, _ := newClient(t,
		canned{status: http.StatusFound, header: http.Header{"Location": {"http://evil.example/page"}}},
	)
	got, err := c.Fetch(WithManualRedirects(context.Background()), "GET", "https://www.okx.com/help/x", nil,
		map[string]string{"User-Agent": "Mozilla/5.0 test"}, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != http.StatusFound || got.Location != "http://evil.example/page" {
		t.Fatalf("got %d %q", got.Status, got.Location)
	}
	if len(ex.requests) != 1 || ex.requests[0].UserAgent != "Mozilla/5.0 test" {
		t.Fatalf("requests %+v", ex.requests)
	}
}

func TestFetchFollowsRedirectsByDefault(t *testing.T) {
	c, ex, _ := newClient(t,
		canned{status: http.StatusFound, header: http.Header{"Location": {"https://www.okx.com/help/final"}}},
		ok("final"),
	)
	got, err := c.Fetch(context.Background(), "GET", "https://www.okx.com/help/x", nil, nil, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != http.StatusOK || string(got.Body) != "final" || got.Location != "" || len(ex.requests) != 2 {
		t.Fatalf("got %d %q %q after %d requests", got.Status, got.Body, got.Location, len(ex.requests))
	}
}

func TestFetchReportsRateLimitWithRetryAfterWhenBudgetEnds(t *testing.T) {
	c, _, _ := newClient(t, canned{status: http.StatusTooManyRequests, header: http.Header{"Retry-After": {"30"}}})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := c.Fetch(ctx, "GET", "https://www.okx.com/help/x", nil, nil, nil, -1)
	var limited *RateLimitedError
	if !errors.As(err, &limited) || limited.RetryAfter != 30*time.Second || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestFetchRefusesARedirectToAHostThatIsNotAllowed(t *testing.T) {
	for _, target := range []string{
		"https://evil.example/page", "http://www.okx.com/plain", "https://127.0.0.1/admin", "https://www.okx.com.evil.example/",
	} {
		c, ex, _ := newClient(t,
			canned{status: http.StatusFound, header: http.Header{"Location": {"https://www.okx.com/help/second"}}},
			canned{status: http.StatusFound, header: http.Header{"Location": {target}}},
			ok("must not be read"),
		)
		got, err := c.Fetch(context.Background(), "GET", "https://www.okx.com/help/x", nil, nil, nil, -1)
		if !errors.Is(err, ErrHostNotAllowed) || got != nil || len(ex.requests) != 2 {
			t.Fatalf("%s: %v %v after %d requests", target, got, err, len(ex.requests))
		}
	}
}

func TestFetchRefusesTheFirstHostWithoutARequest(t *testing.T) {
	for _, target := range []string{"https://evil.example/", "http://www.okx.com/", "ftp://www.okx.com/", "https://user@evil.example/"} {
		c, ex, _ := newClient(t, ok("must not be read"))
		if _, err := c.Fetch(context.Background(), "GET", target, nil, nil, nil, -1); !errors.Is(err, ErrHostNotAllowed) || len(ex.requests) != 0 {
			t.Fatalf("%s: %v after %d requests", target, err, len(ex.requests))
		}
	}
}

func TestFetchStopsAfterTenRedirects(t *testing.T) {
	again := canned{status: http.StatusFound, header: http.Header{"Location": {"https://www.okx.com/help/x"}}}
	hops := make([]canned, 12)
	for i := range hops {
		hops[i] = again
	}
	c, ex, _ := newClient(t, hops...)
	_, err := c.Fetch(context.Background(), "GET", "https://www.okx.com/help/x", nil, nil, nil, -1)
	if err == nil || errors.Is(err, ErrHostNotAllowed) || len(ex.requests) != 10 {
		t.Fatalf("%v after %d requests", err, len(ex.requests))
	}
}

func TestFetchRefusesAnAnswerOverTheLimit(t *testing.T) {
	c, _, _ := newClient(t, ok(strings.Repeat("x", FetchLimit+1)))
	if _, err := c.Fetch(context.Background(), "GET", "https://www.okx.com/help/x", nil, nil, nil, -1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	c, _, _ = newClient(t, ok(strings.Repeat("x", FetchLimit)))
	if got, err := c.Fetch(context.Background(), "GET", "https://www.okx.com/help/x", nil, nil, nil, -1); err != nil || len(got.Body) != FetchLimit {
		t.Fatalf("an answer of exactly the limit was refused: %v", err)
	}
}

func TestFetchCountsAHostInAnySpellingAsOne(t *testing.T) {
	c, ex, _ := newClient(t, canned{status: http.StatusTeapot}, ok("must not be read"))
	_, err := c.Fetch(context.Background(), "GET", "https://API.Kraken.com/0/public/Time", nil, nil, nil, -1)
	var banned *budget.BannedError
	if !errors.As(err, &banned) || banned.Host != "api.kraken.com" {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Fetch(context.Background(), "GET", "https://api.kraken.com/0/public/Time", nil, nil, nil, -1); !errors.As(err, &banned) || len(ex.requests) != 1 {
		t.Fatalf("a banned host was asked again: %v, %d requests", err, len(ex.requests))
	}
}
