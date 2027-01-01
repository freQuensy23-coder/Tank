package webpage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func fetcherWithFirecrawl(t *testing.T, handler http.HandlerFunc, capture captureFunc) *Fetcher {
	t.Helper()
	if capture == nil {
		capture = func(_ context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
			t.Errorf("tank-capture was asked for %s", r.URL)
			return captureapi.FetchResponse{}, io.EOF
		}
	}
	f, err := New(Deps{
		Gen: generation(t, config.Settings{
			GatewayKey:      "FAKE-gateway-key",
			FirecrawlAPIKey: "fc-test-secret-key",
		}),
		Clock: testkit.Clock(), Capture: capture, Transport: testkit.Transport(t, handler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestXStatusURLUsesFxTwitterFreeAndFormatsQuoteAndArticle(t *testing.T) {
	var asked []string
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host+r.URL.Path)
		if r.Host != "api.fxtwitter.com" {
			t.Errorf("unexpected host %s", r.Host)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"code": 200,
			"tweet": {
				"url": "https://x.com/alice/status/12345",
				"text": "Breaking launch announcement",
				"created_at": "Thu Dec 31 10:00:00 +0000 2026",
				"author": {"name": "Alice", "screen_name": "alice"},
				"article": {"title": "Deep Dive", "content": {"blocks": [{"text": "Paragraph one."}]}},
				"quote": {"text": "Earlier hint", "author": {"name": "Bob", "screen_name": "bob"}}
			}
		}`)
	})
	got, err := get(t, f, "https://x.com/alice/status/12345")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "api.fxtwitter.com/alice/status/12345" {
		t.Fatalf("asked=%v", asked)
	}
	if got.Status != 200 || got.FinalURL != "https://x.com/alice/status/12345" ||
		!strings.Contains(got.Text, "Alice (@alice)") ||
		!strings.Contains(got.Text, "Breaking launch announcement") ||
		!strings.Contains(got.Text, "Deep Dive") ||
		!strings.Contains(got.Text, "Paragraph one.") ||
		!strings.Contains(got.Text, "Quoted post:\nBob (@bob)\n\nEarlier hint") {
		t.Fatalf("unexpected page: %+v", got)
	}
}

func TestRedirectToXStatusUsesFxTwitter(t *testing.T) {
	var asked []string
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host+r.URL.Path)
		switch r.Host {
		case "t.co":
			w.Header().Set("Location", "https://twitter.com/i/web/status/999")
			w.WriteHeader(http.StatusFound)
		case "api.fxtwitter.com":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":200,"tweet":{"url":"https://x.com/org/status/999","text":"Official post","author":{"name":"Org","screen_name":"org"}}}`)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	})
	got, err := get(t, f, "https://t.co/short")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[1] != "api.fxtwitter.com/i/status/999" || got.FinalURL != "https://x.com/org/status/999" || !strings.Contains(got.Text, "Official post") {
		t.Fatalf("asked=%v got=%+v", asked, got)
	}
}

func TestGoogleNewsConsentResolvesViaBatchExecuteAndFallsBackToFirecrawl(t *testing.T) {
	var steps []string
	f := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
		steps = append(steps, r.Method+" "+r.Host+r.URL.Path)
		switch {
		case r.Host == "news.google.com" && r.URL.Path == "/rss/articles/CBMiTEST":
			if !strings.Contains(r.Header.Get("Cookie"), "SOCS=") {
				w.Header().Set("Location", "https://consent.google.com/m?continue=https://news.google.com/rss/articles/CBMiTEST")
				w.WriteHeader(http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<c-wiz data-n-a-sg="SIG123" data-n-a-ts="1798805383" data-n-a-id="CBMiTEST"></c-wiz>`)
		case r.Host == "consent.google.com":
			page(w, "Before you continue to Google")
		case r.Host == "news.google.com" && r.URL.Path == "/_/DotsSplashUi/data/batchexecute":
			_, _ = io.WriteString(w, ")]}'\n\n[[\"wrb.fr\",\"Fbv4je\",\"[\\\"garturlres\\\",\\\"https://www.reuters.com/markets/story/\\\",1]\",null,null,null,\"generic\"]]\n")
		case r.Host == "www.reuters.com":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Host == "api.firecrawl.dev" && r.URL.Path == "/v2/scrape":
			if r.Header.Get("Authorization") != "Bearer fc-test-secret-key" {
				t.Errorf("missing auth header")
			}
			var reqBody map[string]any
			if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
				t.Fatal(err)
			}
			if reqBody["url"] != "https://www.reuters.com/markets/story/" {
				t.Errorf("unexpected firecrawl url: %v", reqBody["url"])
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":true,"data":{"markdown":"# Reuters Headline\n\nFull article body.","metadata":{"url":"https://www.reuters.com/markets/story/","statusCode":200}}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)
	got, err := get(t, f, "https://news.google.com/rss/articles/CBMiTEST")
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalURL != "https://www.reuters.com/markets/story/" || !strings.Contains(got.Text, "Full article body.") {
		t.Fatalf("steps=%v got=%+v", steps, got)
	}
}

func TestHardAndSoftBlocksFallBackToFirecrawlButNotExchangeOrNormalArticles(t *testing.T) {
	for _, status := range []int{401, 403, 429, 451, 503} {
		f := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "api.firecrawl.dev" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":{"markdown":"# Recovered","metadata":{"url":"https://www.coindesk.com/story","statusCode":200}}}`)
				return
			}
			w.WriteHeader(status)
		}, nil)
		got, err := get(t, f, "https://www.coindesk.com/story")
		if err != nil || got.Text != "# Recovered" {
			t.Fatalf("status %d: got=%+v err=%v", status, got, err)
		}
	}

	softPages := []string{
		`<html><head><title>Vercel Security Checkpoint</title></head><body>Failed to verify your browser</body></html>`,
		`<html><head><title>Just a moment...</title></head><body>Enable JavaScript and cookies to continue <script>_cf_chl_opt</script></body></html>`,
		`<html><head><title>Access Denied</title></head><body>Reference #18.abc</body></html>`,
		`<html><body>Are you a robot? Bloomberg Terms of Service</body></html>`,
	}
	for i, html := range softPages {
		f := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "api.firecrawl.dev" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":{"markdown":"Clean content","metadata":{"url":"https://news.example/p","statusCode":200}}}`)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, html)
		}, nil)
		got, err := get(t, f, "https://news.example/p")
		if err != nil || got.Text != "Clean content" {
			t.Fatalf("soft page %d: got=%+v err=%v", i, got, err)
		}
	}

	firecrawlCalled := false
	longArticle := "<article>" + strings.Repeat("Cloudflare Access Denied Vercel Security Checkpoint analysis. ", 120) + "</article>"
	f := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.firecrawl.dev" {
			firecrawlCalled = true
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, longArticle)
	}, nil)
	if _, err := get(t, f, "https://news.example/long"); err != nil || firecrawlCalled {
		t.Fatalf("long article triggered firecrawl=%v err=%v", firecrawlCalled, err)
	}

	exchangeFallback := false
	ex := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
		exchangeFallback = true
		w.WriteHeader(http.StatusOK)
	}, func(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
		return captureapi.FetchResponse{StatusCode: http.StatusForbidden}, nil
	})
	_, err := get(t, ex, "https://www.okx.com/help/post")
	var statusErr *httpx.StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusForbidden || exchangeFallback {
		t.Fatalf("exchange err=%v fallback=%v", err, exchangeFallback)
	}
}

func TestFirecrawlSecretLeakIsRefusedAndFailurePreservesOriginalError(t *testing.T) {
	leak := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.firecrawl.dev" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":true,"data":{"markdown":"leaked FAKE-gateway-key","metadata":{"url":"https://news.example/p"}}}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}, nil)
	_, err := get(t, leak, "https://news.example/p")
	refused(t, err, fault.ValueError, "Credential-bearing content cannot be stored as evidence")

	fail := fetcherWithFirecrawl(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "api.firecrawl.dev" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}, nil)
	_, err = get(t, fail, "https://news.example/p")
	var statusErr *httpx.StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusTooManyRequests {
		t.Fatalf("expected original 429, got %v", err)
	}
}
