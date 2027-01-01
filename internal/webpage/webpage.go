package webpage

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	longestFetch = 20 * time.Second
	maxRedirects = 5
	maxPageBytes = 2 * 1024 * 1024
	pageTitle    = "Fetched page"
	unknownType  = "application/octet-stream"
)

type CapturePort interface {
	Fetch(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error)
}

type Deps struct {
	Gen       *config.Generation
	Clock     clock.Clock
	Capture   CapturePort
	Transport http.RoundTripper
}

type Fetcher struct {
	clock        clock.Clock
	capture      CapturePort
	transport    http.RoundTripper
	checker      *Checker
	contactHosts []string
	contactAgent string
	browserAgent string
	firecrawlKey string
}

var _ contracts.PageFetcher = (*Fetcher)(nil)

func New(d Deps) (*Fetcher, error) {
	if d.Gen == nil || d.Clock == nil || d.Capture == nil {
		return nil, fault.Config("Page fetches need a configuration, a clock and tank-capture")
	}
	sources, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	agent := record.Str(sources, "evidence_user_agent")
	if agent == "" {
		return nil, fault.Config("sources.yaml has no evidence_user_agent")
	}
	f := &Fetcher{
		clock: d.Clock, capture: d.Capture, checker: NewChecker(d.Gen),
		transport: httpx.NewClient(httpx.Options{
			Connect: longestFetch, ResponseHeader: longestFetch, Read: longestFetch, HTTP1Only: true, UseProxyEnv: true,
			Transport: d.Transport,
		}).Transport,
		contactAgent: d.Gen.Settings().UserAgent, browserAgent: agent,
		firecrawlKey: pytext.Strip(d.Gen.Settings().FirecrawlAPIKey.Reveal()),
	}
	for _, value := range record.List(sources, "sources") {
		source, _ := value.(record.Record)
		limits := record.Map(source, "limits")
		if !record.Truthy(limits["requires_contact_user_agent"]) {
			continue
		}
		host := record.Str(limits, "shared_host")
		if host == "" {
			return nil, fault.Config("Source %s requires a contact user agent but names no shared_host",
				record.Str(source, "source_id"))
		}
		f.contactHosts = append(f.contactHosts, host)
	}
	return f, nil
}

func (f *Fetcher) Fetch(ctx context.Context, address string, limit time.Duration) (contracts.Page, error) {
	target, err := f.checker.fetchable(address)
	if err != nil {
		return contracts.Page{}, err
	}
	limit = min(limit, longestFetch)
	bounded, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	page, err := f.fetchWithFallback(bounded, address, address, target, true)
	if err == nil {
		return page, nil
	}
	if ctx.Err() != nil {
		return contracts.Page{}, ctx.Err()
	}
	if errors.Is(bounded.Err(), context.DeadlineExceeded) && !answered(err) {
		return contracts.Page{}, fault.Wrap(fault.ReadTimeout, httpx.StripURL(err), "Page not received within %s s",
			strconv.FormatFloat(limit.Seconds(), 'g', 6, 64))
	}
	return contracts.Page{}, httpx.Classify(err)
}

func (f *Fetcher) fetchWithFallback(ctx context.Context, originalAddress, startAddress string, target *url.URL, allowGoogleNews bool) (contracts.Page, error) {
	if handle, statusID, ok := xStatusTarget(target); ok {
		if page, found, err := f.fetchXStatus(ctx, originalAddress, handle, statusID); err != nil {
			return contracts.Page{}, err
		} else if found {
			return page, nil
		}
		if page, found, err := f.scrapeFirecrawl(ctx, originalAddress, startAddress); err != nil {
			return contracts.Page{}, err
		} else if found {
			return page, nil
		}
	}
	page, lastURL, err := f.follow(ctx, originalAddress, startAddress, target)
	if err == nil {
		if allowGoogleNews && needsGoogleNewsResolve(target, page.FinalURL, page.Body) {
			if dest, ok := f.resolveGoogleNews(ctx, target, page.Body); ok {
				if destTarget, checkErr := f.checker.fetchable(dest); checkErr == nil {
					if resolved, resErr := f.fetchWithFallback(ctx, originalAddress, dest, destTarget, false); resErr == nil {
						return resolved, nil
					}
				}
			}
		}
		if f.firecrawlKey != "" && isSoftBlock(page.FinalURL, page.Body, page.Text) {
			if scraped, found, scrapeErr := f.scrapeFirecrawl(ctx, originalAddress, page.FinalURL); scrapeErr != nil {
				return contracts.Page{}, scrapeErr
			} else if found {
				return scraped, nil
			}
		}
		return page, nil
	}
	if f.firecrawlKey != "" && isBlockedStatus(err) && ctx.Err() == nil {
		if scraped, found, scrapeErr := f.scrapeFirecrawl(ctx, originalAddress, lastURL); scrapeErr != nil {
			return contracts.Page{}, scrapeErr
		} else if found {
			return scraped, nil
		}
	}
	return contracts.Page{}, err
}

func answered(err error) bool {
	var status *httpx.StatusError
	return errors.As(err, &status) || fault.IsRefusal(err) || fault.KindOf(err) == string(fault.TooManyRedirects)
}

type answer struct {
	next        string
	status      int
	contentType string
	body        []byte
}

func (f *Fetcher) follow(ctx context.Context, originalAddress, startAddress string, target *url.URL) (contracts.Page, string, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return contracts.Page{}, startAddress, err
	}
	final := startAddress
	for hop := range maxRedirects + 1 {
		if err := ctx.Err(); err != nil {
			return contracts.Page{}, final, err
		}
		if hop > 0 {
			if handle, statusID, ok := xStatusTarget(target); ok {
				if page, found, xErr := f.fetchXStatus(ctx, originalAddress, handle, statusID); xErr != nil {
					return contracts.Page{}, final, xErr
				} else if found {
					return page, page.FinalURL, nil
				}
			}
		}
		var got answer
		if httpx.IsExchangeHost(target.Hostname()) {
			got, err = f.captured(ctx, target, final)
		} else {
			got, err = f.direct(ctx, jar, target, final)
		}
		if err != nil {
			return contracts.Page{}, final, err
		}
		if got.next == "" {
			page, pageErr := f.page(originalAddress, final, got)
			return page, final, pageErr
		}
		final = got.next
		if target, err = f.checker.fetchable(final); err != nil {
			return contracts.Page{}, final, err
		}
	}
	return contracts.Page{}, final, fault.Wrap(fault.TooManyRedirects, nil, "Page redirected more than %d times", maxRedirects)
}

func (f *Fetcher) page(address, final string, got answer) (contracts.Page, error) {
	if err := f.checker.Content(got.body); err != nil {
		return contracts.Page{}, err
	}
	if got.contentType == "" {
		got.contentType = unknownType
	}
	return contracts.Page{
		URL: address, FinalURL: final, Status: got.status, ContentType: got.contentType, Body: got.body,
		Text: Text(got.body), Title: pageTitle, FetchedAt: f.clock.Now(),
	}, nil
}

func (f *Fetcher) direct(ctx context.Context, jar http.CookieJar, target *url.URL, address string) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return answer{}, err
	}
	for name, value := range f.headers(target) {
		req.Header.Set(name, value)
	}
	for _, cookie := range jar.Cookies(target) {
		req.AddCookie(cookie)
	}
	resp, err := f.transport.RoundTrip(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	jar.SetCookies(target, resp.Cookies())
	if values := resp.Header.Values("Location"); len(values) > 0 && isRedirect(resp.StatusCode) {
		return redirected(address, strings.Join(values, ", "))
	}
	if !succeeded(resp.StatusCode) {
		return answer{}, httpx.NewStatusError(resp, nil)
	}
	body, err := httpx.ReadLimited(resp, maxPageBytes)
	if errors.Is(err, httpx.ErrTooLarge) {
		return answer{}, tooLarge()
	}
	return answer{
		status: resp.StatusCode, contentType: strings.Join(resp.Header.Values("Content-Type"), ", "), body: body,
	}, err
}

func (f *Fetcher) captured(ctx context.Context, target *url.URL, address string) (answer, error) {
	got, err := f.capture.Fetch(ctx, captureapi.FetchRequest{
		Method: http.MethodGet, URL: target.String(), Headers: f.headers(target), Redirects: captureapi.RedirectsManual,
	})
	if err != nil {
		return answer{}, err
	}
	if got.Location != nil && *got.Location != "" && isRedirect(got.StatusCode) {
		return redirected(address, *got.Location)
	}
	if !succeeded(got.StatusCode) {
		return answer{}, httpx.NewStatusError(&http.Response{
			StatusCode: got.StatusCode, Header: http.Header{}, Request: &http.Request{URL: target},
		}, nil)
	}
	body := got.BodyB64
	if body == nil {
		body = []byte(got.Body)
	}
	if len(body) > maxPageBytes {
		return answer{}, tooLarge()
	}
	return answer{status: got.StatusCode, contentType: got.ContentType, body: body}, nil
}

func (f *Fetcher) headers(target *url.URL) map[string]string {
	host := pytext.Lower(target.Hostname())
	for _, known := range f.contactHosts {
		if host == known || strings.HasSuffix(host, "."+known) {
			return map[string]string{"User-Agent": f.contactAgent}
		}
	}
	return map[string]string{
		"User-Agent":      f.browserAgent,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
	}
}

func redirected(from, to string) (answer, error) {
	base, err := normalize(clean(from))
	if err != nil {
		return answer{}, err
	}
	next, err := join(base, to)
	if err != nil {
		return answer{}, err
	}
	return answer{next: next.String()}, nil
}

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func succeeded(status int) bool { return status >= 200 && status < 300 }

func tooLarge() error { return fault.Value("Page exceeds 2 MB") }
