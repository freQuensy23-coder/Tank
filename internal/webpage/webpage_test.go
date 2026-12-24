package webpage

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const patience = 10 * time.Second

func fetcher(t *testing.T, transport http.RoundTripper, capture captureFunc) *Fetcher {
	t.Helper()
	if capture == nil {
		capture = func(_ context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
			t.Errorf("tank-capture was asked for %s", r.URL)
			return captureapi.FetchResponse{}, io.EOF
		}
	}
	f, err := New(Deps{
		Gen: generation(t, config.Settings{GatewayKey: "FAKE-gateway-key"}), Clock: testkit.Clock(), Capture: capture,
		Transport: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func served(t *testing.T, handler http.HandlerFunc) *Fetcher {
	t.Helper()
	return fetcher(t, testkit.Transport(t, handler), nil)
}

func unreachable(t *testing.T) http.RoundTripper {
	return testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("core asked for %s", r.URL)
		return nil, io.EOF
	})
}

func page(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/html")
	_, _ = io.WriteString(w, "<p>"+text+"</p>")
}

func get(t *testing.T, f *Fetcher, address string) (contracts.Page, error) {
	t.Helper()
	return f.Fetch(testkit.Context(t), address, patience)
}

func refused(t *testing.T, err error, kind fault.Kind, text string) {
	t.Helper()
	if err == nil || fault.KindOf(err) != string(kind) || err.Error() != text {
		t.Fatalf("%s %v, want %s %s", fault.KindOf(err), err, kind, text)
	}
}

func TestPort_follows_redirect_chain_and_stores_final_page(t *testing.T) {
	var seen []string
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Host+r.URL.Path)
		switch {
		case r.Host == "news.google.com":
			http.SetCookie(w, &http.Cookie{Name: "consent", Value: "yes", Domain: "google.com"})
			w.Header().Set("Location", "https://www.theblock.co/post/1")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/post/1":
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1"})
			w.Header().Set("Location", "/post/1/story")
			w.WriteHeader(http.StatusMovedPermanently)
		default:
			if got := r.Header.Get("Cookie"); got != "seen=1" {
				t.Errorf("cookies %q", got)
			}
			page(w, "Final story")
		}
	})
	got, err := get(t, f, "https://news.google.com/rss/articles/abc")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{
		"news.google.com/rss/articles/abc", "www.theblock.co/post/1", "www.theblock.co/post/1/story",
	}) {
		t.Fatal(seen)
	}
	if got.Text != "Final story" || got.FinalURL != "https://www.theblock.co/post/1/story" || got.Status != 200 ||
		got.URL != "https://news.google.com/rss/articles/abc" || got.ContentType != "text/html" ||
		string(got.Body) != "<p>Final story</p>" || got.Title != "Fetched page" || !got.FetchedAt.Equal(testkit.Now()) {
		t.Fatalf("%+v", got)
	}
}

func TestPort_redirect_limit(t *testing.T) {
	for redirects, accepted := range map[int]bool{5: true, 6: false} {
		f := served(t, func(w http.ResponseWriter, r *http.Request) {
			hop, _ := strconv.Atoi(strings.Trim(r.URL.Path, "/"))
			if hop < redirects {
				w.Header().Set("Location", fmt.Sprintf("/%d", hop+1))
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
			page(w, "done")
		})
		got, err := get(t, f, "https://example.com/0")
		if accepted {
			if err != nil || got.FinalURL != "https://example.com/5" {
				t.Fatalf("%+v %v", got, err)
			}
			continue
		}
		refused(t, err, fault.TooManyRedirects, "Page redirected more than 5 times")
	}
}

func refusals() map[string]string {
	return map[string]string{
		"http://example.com/plain":                 "Only HTTPS evidence fetches are allowed",
		"https://example.com/p?api_key=abc":        "Credential-bearing URLs cannot be stored as evidence",
		"https://user:pw@example.com/p":            "Credential-bearing URLs cannot be stored as evidence",
		"https://example.com/p/FAKE%2Dgateway-key": "Credential-bearing URLs cannot be stored as evidence",
		"https://example.com:port/":                "Invalid URL",
	}
}

func TestPort_each_redirect_hop_passes_the_url_checks(t *testing.T) {
	for location, text := range refusals() {
		requests := 0
		f := served(t, func(w http.ResponseWriter, _ *http.Request) {
			requests++
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		})
		_, err := get(t, f, "https://example.com/start")
		refused(t, err, fault.ValueError, text)
		if requests != 1 {
			t.Fatalf("%s: %d requests", location, requests)
		}
	}
}

func TestARefusedAddressIsNeverRequested(t *testing.T) {
	f := fetcher(t, unreachable(t), nil)
	addresses := refusals()
	addresses["https:///nowhere"] = "Invalid URL"
	for address, text := range addresses {
		_, err := get(t, f, address)
		refused(t, err, fault.ValueError, text)
	}
}

func pointer(text string) *string { return &text }

func TestPort_exchange_hops_go_through_tank_capture_one_hop_at_a_time(t *testing.T) {
	const exchange, final = "https://www.binance.com/en/support/announcement/abc", "https://www.okx.com/help/final"
	var asked []captureapi.FetchRequest
	f := fetcher(t, testkit.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" {
			t.Errorf("core reached %s", r.Host)
		}
		w.Header().Set("Location", exchange)
		w.WriteHeader(http.StatusFound)
	})), func(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
		if _, limited := ctx.Deadline(); !limited {
			t.Error("no deadline")
		}
		asked = append(asked, r)
		if len(asked) == 1 {
			return captureapi.FetchResponse{StatusCode: 302, Location: pointer(final)}, nil
		}
		return captureapi.FetchResponse{StatusCode: 200, ContentType: "text/html", Body: "<p>x</p>"}, nil
	})
	got, err := get(t, f, "https://example.com/link")
	if err != nil || got.FinalURL != final || got.Text != "x" || got.ContentType != "text/html" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(asked) != 2 || asked[0].URL != exchange || asked[1].URL != final {
		t.Fatalf("%+v", asked)
	}
	for _, r := range asked {
		if r.Method != "GET" || r.Redirects != "manual" || r.Headers["User-Agent"] != f.browserAgent {
			t.Fatalf("%+v", r)
		}
	}
}

func TestPort_redirect_returned_by_tank_capture_passes_the_url_checks(t *testing.T) {
	for location, text := range map[string]string{
		"http://www.okx.com/plain":       "Only HTTPS evidence fetches are allowed",
		"https://example.com/p?apikey=1": "Credential-bearing URLs cannot be stored as evidence",
	} {
		f := fetcher(t, unreachable(t), func(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
			return captureapi.FetchResponse{StatusCode: 301, Location: &location}, nil
		})
		_, err := get(t, f, "https://www.okx.com/help/x")
		refused(t, err, fault.ValueError, text)
	}
}

func TestPagesOfTankCaptureKeepTheRulesOfOtherPages(t *testing.T) {
	answer := func(r captureapi.FetchResponse, err error) (contracts.Page, error) {
		f := fetcher(t, unreachable(t), func(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
			return r, err
		})
		return get(t, f, "https://www.okx.com/help/x")
	}
	got, err := answer(captureapi.FetchResponse{StatusCode: 200, BodyB64: []byte("a\xff")}, nil)
	if err != nil || string(got.Body) != "a\xff" || got.ContentType != "application/octet-stream" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = answer(captureapi.FetchResponse{StatusCode: 200, BodyB64: make([]byte, maxPageBytes)}, nil); err != nil {
		t.Fatal(err)
	}
	_, err = answer(captureapi.FetchResponse{StatusCode: 200, BodyB64: make([]byte, maxPageBytes+1)}, nil)
	refused(t, err, fault.ValueError, "Page exceeds 2 MB")
	for _, status := range []int{302, 403, 500} {
		_, err = answer(captureapi.FetchResponse{StatusCode: status}, nil)
		var failure *httpx.StatusError
		if !errors.As(err, &failure) || failure.Status != status {
			t.Fatalf("%d gives %v", status, err)
		}
	}
	limited := &contracts.RateLimitedError{Text: "RATE_LIMITED", After: 30 * time.Second}
	if _, err = answer(captureapi.FetchResponse{}, limited); !errors.Is(err, limited) {
		t.Fatal(err)
	}
	_, err = answer(captureapi.FetchResponse{}, fault.Wrap(fault.ReadTimeout, nil, "NO_ANSWER"))
	refused(t, err, fault.ReadTimeout, "NO_ANSWER")
}

func TestPort_capture_hop_is_bound_by_the_fetch_deadline(t *testing.T) {
	f := fetcher(t, testkit.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://www.okx.com/help/x")
		w.WriteHeader(http.StatusFound)
	})), func(ctx context.Context, _ captureapi.FetchRequest) (captureapi.FetchResponse, error) {
		<-ctx.Done()
		return captureapi.FetchResponse{}, ctx.Err()
	})
	_, err := f.Fetch(testkit.Context(t), "https://example.com/start", 250*time.Millisecond)
	refused(t, err, fault.ReadTimeout, "Page not received within 0.25 s")
}

func TestPort_redirect_hops_share_one_deadline(t *testing.T) {
	var hops atomic.Int32
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(120 * time.Millisecond):
		}
		w.Header().Set("Location", "/again")
		w.WriteHeader(http.StatusFound)
	})
	_, err := f.Fetch(testkit.Context(t), "https://example.com/start", 200*time.Millisecond)
	refused(t, err, fault.ReadTimeout, "Page not received within 0.2 s")
	if n := hops.Load(); n > 2 {
		t.Fatalf("%d hops", n)
	}
}

func TestPort_browser_headers_for_news_and_contact_agent_for_declared_hosts(t *testing.T) {
	seen := map[string]http.Header{}
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		seen[r.Host] = r.Header.Clone()
		page(w, "ok")
	})
	for _, address := range []string{
		"https://www.theblock.co/post/1", "https://announcements.bybit.com/en/", "https://www.sec.gov/x",
	} {
		if _, err := get(t, f, address); err != nil {
			t.Fatal(err)
		}
	}
	for _, host := range []string{"www.theblock.co", "announcements.bybit.com"} {
		h := seen[host]
		if agent := h.Get("User-Agent"); !strings.HasPrefix(agent, "Mozilla/5.0 ") || strings.Contains(agent, "Tank") ||
			!strings.HasPrefix(h.Get("Accept"), "text/html") || h.Get("Accept-Language") != "en-US,en;q=0.9" {
			t.Fatalf("%s got %v", host, h)
		}
	}
	if h := seen["www.sec.gov"]; h.Get("User-Agent") != contactAgent || h.Get("Accept-Language") != "" ||
		h.Get("Accept") != "*/*" {
		t.Fatalf("%v", h)
	}
}

func TestEveryOtherStatusIsAFailureWithItsHeaders(t *testing.T) {
	for _, status := range []int{300, 301, 304, 400, 401, 403, 404, 410, 429, 451, 500, 502, 503} {
		f := served(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		})
		_, err := get(t, f, "https://example.com/page")
		var failure *httpx.StatusError
		if !errors.As(err, &failure) || failure.Status != status || failure.Header.Get("Retry-After") != "30" {
			t.Fatalf("%d gives %T %v", status, err, err)
		}
		if strings.Contains(err.Error(), "example.com") {
			t.Fatalf("the error shows the address: %v", err)
		}
	}
	for _, status := range []int{200, 201, 203, 206} {
		f := served(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "text")
		})
		if got, err := get(t, f, "https://example.com/page"); err != nil || got.Status != status || got.Text != "text" {
			t.Fatalf("%d gives %+v %v", status, got, err)
		}
	}
}

func TestPort_slow_headers_and_dripping_bodies_end_at_the_deadline(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"delayed headers": func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"slow drip": func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				_, _ = io.WriteString(w, "x")
				_ = http.NewResponseController(w).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Millisecond):
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			closed := make(chan struct{})
			f := served(t, func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				handler(w, r)
			})
			_, err := f.Fetch(testkit.Context(t), "https://example.com/page", 150*time.Millisecond)
			refused(t, err, fault.ReadTimeout, "Page not received within 0.15 s")
			if !httpx.IsTimeout(err) {
				t.Fatal("not a timeout of the source")
			}
			<-closed
		})
	}
}

func TestTheLimitIsNeverLongerThanTwentySeconds(t *testing.T) {
	var left time.Duration
	f := fetcher(t, testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		deadline, _ := r.Context().Deadline()
		left = time.Until(deadline)
		return nil, io.ErrUnexpectedEOF
	}), nil)
	_, err := f.Fetch(testkit.Context(t), "https://example.com/page", time.Hour)
	if left > 20*time.Second || left < 15*time.Second {
		t.Fatal(left)
	}
	if fault.KindOf(err) != string(fault.RemoteProtocolError) {
		t.Fatalf("%s %v", fault.KindOf(err), err)
	}
}

func TestPort_caller_cancellation_propagates_and_closes_body(t *testing.T) {
	started, closed := make(chan struct{}), make(chan struct{})
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		defer close(closed)
		_, _ = io.WriteString(w, "first")
		_ = http.NewResponseController(w).Flush()
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(testkit.Context(t))
	go func() {
		<-started
		cancel()
	}()
	_, err := f.Fetch(ctx, "https://example.com/page", patience)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-closed
}

func TestPort_exact_two_mib_boundary(t *testing.T) {
	for extra, accepted := range map[int]bool{0: true, 1: false} {
		f := served(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(bytes.Repeat([]byte("x"), maxPageBytes+extra))
		})
		got, err := get(t, f, "https://example.com/page")
		if accepted {
			if err != nil || len(got.Body) != 2*1024*1024 {
				t.Fatalf("%d bytes %v", len(got.Body), err)
			}
			continue
		}
		refused(t, err, fault.ValueError, "Page exceeds 2 MB")
	}
}

type endless struct{ read *int64 }

func (e endless) Read(p []byte) (int, error) {
	clear(p)
	*e.read += int64(len(p))
	return len(p), nil
}

func TestCompressedPagesAreMeasuredAfterDecompression(t *testing.T) {
	for name, pack := range map[string]func(io.Writer) io.WriteCloser{
		"gzip": func(w io.Writer) io.WriteCloser { return gzip.NewWriter(w) },
		"zstd": func(w io.Writer) io.WriteCloser {
			packed, err := zstd.NewWriter(w)
			if err != nil {
				t.Fatal(err)
			}
			return packed
		},
	} {
		var unpacked int64
		bomb := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", name)
			packed := pack(w)
			_, _ = io.CopyN(packed, endless{&unpacked}, 1<<30)
			_ = packed.Close()
		}
		_, err := get(t, served(t, bomb), "https://example.com/bomb")
		refused(t, err, fault.ValueError, "Page exceeds 2 MB")
		small := func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", name)
			packed := pack(w)
			_, _ = io.WriteString(packed, "<p>packed</p>")
			_ = packed.Close()
		}
		if got, err := get(t, served(t, small), "https://example.com/page"); err != nil || string(got.Body) != "<p>packed</p>" {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	broken := served(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = io.WriteString(w, "not gzip")
	})
	if _, err := get(t, broken, "https://example.com/page"); !httpx.IsHTTPError(err) || httpx.IsTimeout(err) {
		t.Fatalf("%s %v", fault.KindOf(err), err)
	}
}

func TestAPageWithASecretIsRefused(t *testing.T) {
	f := served(t, func(w http.ResponseWriter, _ *http.Request) { page(w, "key FAKE-gateway-key") })
	_, err := get(t, f, "https://example.com/page")
	refused(t, err, fault.ValueError, "Credential-bearing content cannot be stored as evidence")
}

func TestAddressesAreSentAsPythonSendsThem(t *testing.T) {
	var seen []string
	f := served(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Host+r.RequestURI)
		if r.URL.Path == "/start" {
			w.Header().Set("Location", "/found?q=a b&c=\u00fc")
			w.WriteHeader(http.StatusFound)
			return
		}
		page(w, "ok")
	})
	got, err := get(t, f, "https://example.com/start?q=two words&x=\u20ac#part one")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{
		"example.com/start?q=two%20words&x=%E2%82%AC", "example.com/found?q=a%20b&c=%C3%BC",
	}; !slices.Equal(seen, want) || got.FinalURL != "https://example.com/found?q=a%20b&c=%C3%BC" {
		t.Fatalf("%q %s", seen, got.FinalURL)
	}
}

func TestTankCaptureGetsAnEncodedAddress(t *testing.T) {
	var asked string
	f := fetcher(t, unreachable(t), func(_ context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
		asked = r.URL
		return captureapi.FetchResponse{StatusCode: 200, Body: "x"}, nil
	})
	const address = "https://www.okx.com/help?q=two words"
	got, err := get(t, f, address)
	if err != nil || asked != "https://www.okx.com/help?q=two%20words" || got.FinalURL != address {
		t.Fatalf("%q %+v %v", asked, got, err)
	}
}

func TestNewChecksTheConfiguration(t *testing.T) {
	for name, sources := range map[string]string{
		"no agent": "sources: []\n",
		"no host":  "evidence_user_agent: x\nsources:\n- source_id: S1\n  limits: {requires_contact_user_agent: true}\n",
	} {
		gen, err := config.NewTestGeneration(config.Settings{UserAgent: "x"}, map[string][]byte{"sources.yaml": []byte(sources)}, "t", "t")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := New(Deps{Gen: gen, Clock: testkit.Clock(), Capture: captureFunc(nil)}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(Deps{}); err == nil {
		t.Error("nothing at all was accepted")
	}
}
