package webpage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	fxTwitterBase       = "https://api.fxtwitter.com"
	firecrawlScrapeURL  = "https://api.firecrawl.dev/v2/scrape"
	googleBatchExecURL  = "https://news.google.com/_/DotsSplashUi/data/batchexecute"
	googleConsentCookie = "SOCS=CAESHAgBEhJnd3NfMjAyMzA4MTAtMF9SQzIaAmVuIAEaBgiAo_CmBg"
	softBlockMaxText    = 4000
	softBlockScanBytes  = 64 * 1024
)

var (
	gnSigRe = regexp.MustCompile(`data-n-a-sg="([^"]+)"`)
	gnTSRe  = regexp.MustCompile(`data-n-a-ts="(\d+)"`)
	gnIDRe  = regexp.MustCompile(`data-n-a-id="([^"]+)"`)
)

func xStatusTarget(target *url.URL) (handle, statusID string, ok bool) {
	if target == nil {
		return "", "", false
	}
	switch pytext.Lower(target.Hostname()) {
	case "x.com", "www.x.com", "mobile.x.com", "twitter.com", "www.twitter.com", "mobile.twitter.com":
	default:
		return "", "", false
	}
	parts := strings.Split(strings.Trim(target.Path, "/"), "/")
	switch {
	case len(parts) >= 3 && parts[1] == "status" && isASCIIHandle(parts[0]) && isDigits(parts[2]):
		return parts[0], parts[2], true
	case len(parts) >= 4 && parts[0] == "i" && parts[1] == "web" && parts[2] == "status" && isDigits(parts[3]):
		return "i", parts[3], true
	default:
		return "", "", false
	}
}

func isASCIIHandle(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		letter := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		digit := '0' <= c && c <= '9'
		if !letter && !digit && c != '_' {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

type fxTweetResponse struct {
	Code  int      `json:"code"`
	Tweet *fxTweet `json:"tweet"`
}

type fxTweet struct {
	URL       string     `json:"url"`
	Text      string     `json:"text"`
	CreatedAt string     `json:"created_at"`
	Author    fxAuthor   `json:"author"`
	Quote     *fxTweet   `json:"quote"`
	Article   *fxArticle `json:"article"`
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
}

type fxArticle struct {
	Title       string `json:"title"`
	PreviewText string `json:"preview_text"`
	Content     struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	} `json:"content"`
}

func formatFXTweet(t *fxTweet) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	name := strings.TrimSpace(t.Author.Name)
	handle := strings.TrimSpace(t.Author.ScreenName)
	switch {
	case name != "" && handle != "":
		fmt.Fprintf(&b, "%s (@%s)\n", name, handle)
	case handle != "":
		fmt.Fprintf(&b, "@%s\n", handle)
	case name != "":
		fmt.Fprintf(&b, "%s\n", name)
	}
	if ts := strings.TrimSpace(t.CreatedAt); ts != "" {
		fmt.Fprintf(&b, "%s\n", ts)
	}
	if text := strings.TrimSpace(t.Text); text != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(text)
	}
	if t.Article != nil {
		if title := strings.TrimSpace(t.Article.Title); title != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(title)
		}
		wroteBlocks := false
		for _, block := range t.Article.Content.Blocks {
			if line := strings.TrimSpace(block.Text); line != "" {
				if b.Len() > 0 {
					b.WriteString("\n\n")
				}
				b.WriteString(line)
				wroteBlocks = true
			}
		}
		if !wroteBlocks {
			if preview := strings.TrimSpace(t.Article.PreviewText); preview != "" {
				if b.Len() > 0 {
					b.WriteString("\n\n")
				}
				b.WriteString(preview)
			}
		}
	}
	if t.Quote != nil {
		if quoted := strings.TrimSpace(formatFXTweet(t.Quote)); quoted != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString("Quoted post:\n")
			b.WriteString(quoted)
		}
	}
	return strings.TrimSpace(b.String())
}

func (f *Fetcher) fetchXStatus(ctx context.Context, originalAddress, handle, statusID string) (contracts.Page, bool, error) {
	endpoint := fxTwitterBase + "/" + handle + "/status/" + statusID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return contracts.Page{}, false, nil
	}
	req.Header.Set("User-Agent", f.contactAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := f.transport.RoundTrip(req)
	if err != nil {
		return contracts.Page{}, false, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if !succeeded(resp.StatusCode) {
		return contracts.Page{}, false, nil
	}
	raw, err := httpx.ReadLimited(resp, maxPageBytes)
	if err != nil {
		return contracts.Page{}, false, nil
	}
	var parsed fxTweetResponse
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Tweet == nil {
		return contracts.Page{}, false, nil
	}
	text := formatFXTweet(parsed.Tweet)
	if text == "" {
		return contracts.Page{}, false, nil
	}
	body := []byte(text)
	if err := f.checker.Content(body); err != nil {
		return contracts.Page{}, false, err
	}
	finalURL := originalAddress
	if cand := strings.TrimSpace(parsed.Tweet.URL); cand != "" {
		if _, err := f.checker.fetchable(cand); err == nil {
			finalURL = cand
		}
	}
	return contracts.Page{
		URL: originalAddress, FinalURL: finalURL, Status: http.StatusOK,
		ContentType: "text/plain; charset=utf-8", Body: body, Text: text, Title: pageTitle, FetchedAt: f.clock.Now(),
	}, true, nil
}

func isGoogleNewsArticleURL(target *url.URL) bool {
	if target == nil || !strings.EqualFold(target.Hostname(), "news.google.com") {
		return false
	}
	return strings.HasPrefix(target.Path, "/rss/articles/") || strings.HasPrefix(target.Path, "/articles/")
}

func needsGoogleNewsResolve(start *url.URL, finalURL string, body []byte) bool {
	if !isGoogleNewsArticleURL(start) {
		return false
	}
	finalParsed, err := url.Parse(finalURL)
	if err != nil {
		return false
	}
	host := pytext.Lower(finalParsed.Hostname())
	if host == "consent.google.com" {
		return true
	}
	return host == "news.google.com" && bytes.Contains(body, []byte("data-n-a-sg="))
}

func extractGoogleNewsParams(body []byte) (sig, articleID string, ts int64, ok bool) {
	mSig := gnSigRe.FindSubmatch(body)
	mTS := gnTSRe.FindSubmatch(body)
	mID := gnIDRe.FindSubmatch(body)
	if len(mSig) < 2 || len(mTS) < 2 || len(mID) < 2 {
		return "", "", 0, false
	}
	parsedTS, err := strconv.ParseInt(string(mTS[1]), 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return string(mSig[1]), string(mID[1]), parsedTS, true
}

func (f *Fetcher) fetchGoogleNewsHTML(ctx context.Context, start *url.URL) ([]byte, bool) {
	current := start.String()
	for range 4 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return nil, false
		}
		for name, value := range f.headers(start) {
			req.Header.Set(name, value)
		}
		req.Header.Set("Cookie", googleConsentCookie)
		resp, err := f.transport.RoundTrip(req)
		if err != nil {
			return nil, false
		}
		if values := resp.Header.Values("Location"); len(values) > 0 && isRedirect(resp.StatusCode) {
			_ = resp.Body.Close()
			hop, err := redirected(current, strings.Join(values, ", "))
			if err != nil || hop.next == "" {
				return nil, false
			}
			parsed, err := f.checker.fetchable(hop.next)
			if err != nil || !strings.HasSuffix(pytext.Lower(parsed.Hostname()), "google.com") {
				return nil, false
			}
			current = hop.next
			continue
		}
		body, readErr := httpx.ReadLimited(resp, maxPageBytes)
		_ = resp.Body.Close()
		if readErr != nil || !succeeded(resp.StatusCode) {
			return nil, false
		}
		return body, true
	}
	return nil, false
}

func (f *Fetcher) resolveGoogleNews(ctx context.Context, start *url.URL, body []byte) (string, bool) {
	sig, articleID, ts, ok := extractGoogleNewsParams(body)
	if !ok {
		fresh, fetched := f.fetchGoogleNewsHTML(ctx, start)
		if !fetched {
			return "", false
		}
		sig, articleID, ts, ok = extractGoogleNewsParams(fresh)
		if !ok {
			return "", false
		}
	}
	inner, err := json.Marshal([]any{
		"garturlreq",
		[]any{
			[]any{"X", "X", []any{"X", "X"}, nil, nil, 1, 1, "US:en", nil, 1, nil, nil, nil, nil, nil, 0, 1},
			"X", "X", 1, []any{1, 1, 1}, 1, 1, nil, 0, 0, nil, 0,
		},
		articleID, ts, sig,
	})
	if err != nil {
		return "", false
	}
	outer, err := json.Marshal([]any{[]any{[]any{"Fbv4je", string(inner), nil, "generic"}}})
	if err != nil {
		return "", false
	}
	form := url.Values{"f.req": {string(outer)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleBatchExecURL, strings.NewReader(form))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", f.browserAgent)
	resp, err := f.transport.RoundTrip(req)
	if err != nil {
		return "", false
	}
	defer func() { _ = resp.Body.Close() }()
	if !succeeded(resp.StatusCode) {
		return "", false
	}
	raw, err := httpx.ReadLimited(resp, maxPageBytes)
	if err != nil {
		return "", false
	}
	return parseGoogleBatchURL(raw)
}

func parseGoogleBatchURL(raw []byte) (string, bool) {
	for line := range strings.Lines(string(raw)) {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		var outer []any
		if err := json.Unmarshal([]byte(trimmed), &outer); err != nil {
			continue
		}
		for _, item := range outer {
			row, ok := item.([]any)
			if !ok || len(row) < 3 || row[0] != "wrb.fr" || row[1] != "Fbv4je" {
				continue
			}
			encoded, ok := row[2].(string)
			if !ok {
				continue
			}
			var inner []any
			if err := json.Unmarshal([]byte(encoded), &inner); err != nil || len(inner) < 2 {
				continue
			}
			if inner[0] == "garturlres" {
				if dest, ok := inner[1].(string); ok && dest != "" {
					return dest, true
				}
			}
		}
	}
	return "", false
}

func isBlockedStatus(err error) bool {
	var status *httpx.StatusError
	if !errors.As(err, &status) {
		return false
	}
	switch status.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests,
		http.StatusUnavailableForLegalReasons, http.StatusServiceUnavailable:
		return true
	default:
		return false
	}
}

func isSoftBlock(finalURL string, body []byte, text string) bool {
	if len(text) > softBlockMaxText {
		return false
	}
	if parsed, err := url.Parse(finalURL); err == nil && strings.EqualFold(parsed.Hostname(), "consent.google.com") {
		return true
	}
	sample := body
	if len(sample) > softBlockScanBytes {
		sample = sample[:softBlockScanBytes]
	}
	lowBody := strings.ToLower(string(sample))
	lowText := strings.ToLower(text)
	if strings.Contains(lowBody, "vercel security checkpoint") || strings.Contains(lowText, "failed to verify your browser") {
		return true
	}
	if (strings.Contains(lowBody, "just a moment") || strings.Contains(lowBody, "attention required! | cloudflare")) &&
		(strings.Contains(lowBody, "cloudflare") || strings.Contains(lowBody, "_cf_chl_opt") ||
			strings.Contains(lowBody, "cf-browser-verification") || strings.Contains(lowText, "enable javascript and cookies to continue")) {
		return true
	}
	if strings.Contains(lowBody, "<title>access denied</title>") ||
		(strings.Contains(lowText, "access denied") && (strings.Contains(lowBody, "edgesuite.net") || strings.Contains(lowText, "reference #"))) {
		return true
	}
	if strings.Contains(lowText, "are you a robot?") && strings.Contains(lowBody, "bloomberg") {
		return true
	}
	if (strings.Contains(lowBody, "awswaf") || strings.Contains(lowBody, "captcha.awswaf.com")) && len(strings.TrimSpace(text)) < 400 {
		return true
	}
	return false
}

type firecrawlScrapeResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Markdown string `json:"markdown"`
		Metadata struct {
			URL        string `json:"url"`
			SourceURL  string `json:"sourceURL"`
			StatusCode int    `json:"statusCode"`
		} `json:"metadata"`
	} `json:"data"`
}

func (f *Fetcher) scrapeFirecrawl(ctx context.Context, originalAddress, targetURL string) (contracts.Page, bool, error) {
	if f.firecrawlKey == "" {
		return contracts.Page{}, false, nil
	}
	parsed, err := f.checker.fetchable(targetURL)
	if err != nil || httpx.IsExchangeHost(parsed.Hostname()) {
		return contracts.Page{}, false, nil
	}
	timeoutMs := int64(15000)
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		left := time.Until(deadline) - time.Second
		if left < 3*time.Second {
			left = 3 * time.Second
		}
		if left.Milliseconds() < timeoutMs {
			timeoutMs = left.Milliseconds()
		}
	}
	payload, err := json.Marshal(map[string]any{
		"url": targetURL, "formats": []string{"markdown"}, "onlyMainContent": true, "timeout": timeoutMs,
	})
	if err != nil {
		return contracts.Page{}, false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, firecrawlScrapeURL, bytes.NewReader(payload))
	if err != nil {
		return contracts.Page{}, false, nil
	}
	req.Header.Set("Authorization", "Bearer "+f.firecrawlKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", f.contactAgent)
	resp, err := f.transport.RoundTrip(req)
	if err != nil {
		return contracts.Page{}, false, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if !succeeded(resp.StatusCode) {
		return contracts.Page{}, false, nil
	}
	raw, err := httpx.ReadLimited(resp, maxPageBytes)
	if err != nil {
		return contracts.Page{}, false, nil
	}
	var scraped firecrawlScrapeResponse
	if err := json.Unmarshal(raw, &scraped); err != nil || !scraped.Success {
		return contracts.Page{}, false, nil
	}
	markdown := strings.TrimSpace(scraped.Data.Markdown)
	if markdown == "" {
		return contracts.Page{}, false, nil
	}
	body := []byte(markdown)
	if len(body) > maxPageBytes {
		return contracts.Page{}, false, fault.Value("Page exceeds 2 MB")
	}
	if err := f.checker.Content(body); err != nil {
		return contracts.Page{}, false, err
	}
	finalURL := targetURL
	for _, cand := range []string{scraped.Data.Metadata.URL, scraped.Data.Metadata.SourceURL} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		if _, err := f.checker.fetchable(cand); err == nil {
			finalURL = cand
			break
		}
	}
	return contracts.Page{
		URL: originalAddress, FinalURL: finalURL, Status: http.StatusOK,
		ContentType: "text/markdown; charset=utf-8", Body: body, Text: markdown, Title: pageTitle, FetchedAt: f.clock.Now(),
	}, true, nil
}
