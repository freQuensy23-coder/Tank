package sandbox

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	fetchTime     = 20 * time.Second
	fetchMargin   = 5 * time.Second
	maxRedirects  = 10
	maxPage       = 32 << 20
	fetchAgent    = "OMA-Agent/1.0 (+web_fetch)"
	fetchAccept   = "text/html, application/xhtml+xml, application/xml;q=0.9, */*;q=0.8"
	rawNote       = "[NOTE: markdown extraction unavailable for this URL — returning raw response. Look for the actual content between HTML tags.]\n\n"
	fetchReport   = "%{stderr}\n%{http_code}\n%{content_type}\n%{redirect_url}\n"
	curlTimedOut  = 28
	reportedLines = 3
)

type fetchArgs struct {
	URL       string   `json:"url"`
	MaxLength *float64 `json:"max_length"`
}

type fetched struct {
	status            int
	contentType, next string
	body              []byte
}

func checkAddress(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" {
		return nil, fault.Value("Invalid URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fault.Value("URL protocol \"%s:\" is not allowed (only http/https)", parsed.Scheme)
	}
	if parsed.Host == "" {
		return nil, fault.Value("Invalid URL")
	}
	return parsed, nil
}

func curlArguments(address string, left time.Duration) []string {
	return []string{
		"curl", "--disable", "--silent", "--show-error", "--globoff", "--compressed",
		"--proto", "=http,https", "--max-time", strconv.FormatFloat(left.Seconds(), 'f', 3, 64),
		"--user-agent", fetchAgent, "--header", "Accept: " + fetchAccept,
		"--write-out", fetchReport, "--url", address,
	}
}

func readReport(stderr string) (page fetched, message string) {
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if len(lines) < reportedLines {
		return fetched{}, strings.TrimSpace(stderr)
	}
	tail := lines[len(lines)-reportedLines:]
	page.status, _ = strconv.Atoi(tail[0])
	page.contentType, page.next = tail[1], tail[2]
	return page, strings.TrimSpace(strings.Join(lines[:len(lines)-reportedLines], "\n"))
}

func (b *Box) download(ctx context.Context, address string, left time.Duration) (fetched, error) {
	body, stderr := &sink{limit: maxPage}, &sink{limit: maxResultUnits}
	done, err := b.run(ctx, command{
		argv: curlArguments(address, left), timeout: left + fetchMargin, stdout: body, stderr: stderr,
	})
	if err != nil {
		return fetched{}, err
	}
	page, message := readReport(stderr.text())
	switch {
	case done.timedOut || done.code == curlTimedOut:
		return fetched{}, timedOutFetch()
	case done.code != 0 && message == "":
		message = "fetch failed"
		fallthrough
	case done.code != 0:
		return fetched{}, fault.Runtime("%s", message)
	}
	page.body = body.data
	return page, nil
}

func timedOutFetch() error {
	return fault.Timeout("Request timed out after %dms", fetchTime.Milliseconds())
}

func (b *Box) fetch(ctx context.Context, address string) (fetched, error) {
	clock := b.sandbox.clock
	start := clock.Mono()
	for range maxRedirects + 1 {
		if _, err := checkAddress(address); err != nil {
			return fetched{}, err
		}
		left := fetchTime - (clock.Mono() - start)
		if left <= 0 {
			return fetched{}, timedOutFetch()
		}
		page, err := b.download(ctx, address, left)
		if err != nil {
			return fetched{}, err
		}
		if page.status < 300 || page.status >= 400 || page.next == "" {
			return page, nil
		}
		address = page.next
	}
	return fetched{}, fault.Runtime("Too many redirects (max %d)", maxRedirects)
}

func fetchTool(ctx context.Context, b *Box, a fetchArgs) (answer, error) {
	if _, err := checkAddress(a.URL); err != nil {
		return answer{}, err
	}
	page, err := b.fetch(ctx, a.URL)
	if err != nil {
		return answer{}, err
	}
	limit := maxResultUnits
	if a.MaxLength != nil && *a.MaxLength >= 1 {
		limit = whole(a.MaxLength, limit)
	}
	return answer{text: present(page, limit)}, nil
}

func decodeBody(page fetched) string {
	reader, err := charset.NewReader(bytes.NewReader(page.body), page.contentType)
	if err != nil {
		return validText(page.body)
	}
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return validText(page.body)
	}
	return validText(decoded)
}

func present(page fetched, limit int) string {
	media, _, err := mime.ParseMediaType(page.contentType)
	if err != nil {
		media, _, _ = strings.Cut(page.contentType, ";")
		media = strings.ToLower(strings.TrimSpace(media))
	}
	if media == "" {
		media = "text/html"
	}
	readable := strings.Contains(media, "html") || strings.Contains(media, "xml") || strings.HasPrefix(media, "text/")
	if page.status < 200 || page.status > 299 || !readable {
		text := validText(page.body)
		if readable {
			text = decodeBody(page)
		}
		return rawNote + truncateResult(pytext.UTF16Prefix(text, limit), 0)
	}
	text := decodeBody(page)
	if strings.Contains(media, "html") {
		text = markdown(text)
	}
	if pytext.UTF16Len(text) > limit {
		text = pytext.UTF16Prefix(text, limit) + "\n\n…[truncated to " + itoa(limit) + " chars]"
	}
	return text
}
