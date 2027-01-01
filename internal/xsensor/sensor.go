package xsensor

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/encoding/unicode"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const (
	RunTimeout   = 130 * time.Second
	checkTimeout = 20 * time.Second
	redirects    = 20
	runHTTPError = "APIFY_RUN_HTTP_ERROR"
	embedURL     = "https://publish.twitter.com/oembed"
)

type Deps struct {
	Token     string
	List      ListConfig
	UserAgent string
	Accounts  []record.Record
	Transport http.RoundTripper
}

type Sensor struct {
	token    string
	list     ListConfig
	accounts []account
	secrets  *redact.Set
	actor    *http.Client
	embed    *http.Client
}

type account struct {
	handle string
	role   any
}

type RunFailedError struct {
	Text    string
	Failure record.Record
}

func (e *RunFailedError) Error() string     { return e.Text }
func (e *RunFailedError) ErrorKind() string { return "ApifyRunFailed" }

var _ contracts.XPosts = (*Sensor)(nil)

func New(d Deps) (*Sensor, error) {
	client := func(timeout time.Duration) *http.Client {
		return httpx.NewClient(httpx.Options{
			Connect: timeout, ResponseHeader: timeout, Read: timeout,
			MaxRedirects: redirects, HTTP1Only: true, UseProxyEnv: true, UserAgent: d.UserAgent, Transport: d.Transport,
		})
	}
	var secretValues []string
	for _, value := range []string{d.Token, d.List.AuthToken, d.List.CSRFToken} {
		if value == "" {
			continue
		}
		escaped := pyrepr.String(value)
		secretValues = append(secretValues, value, escaped[1:len(escaped)-1])
	}
	return &Sensor{
		token:    d.Token,
		list:     d.List,
		accounts: registered(d.Accounts),
		secrets:  redact.NewSet(secretValues...),
		actor:    client(RunTimeout),
		embed:    client(checkTimeout),
	}, nil
}

func registered(configured []record.Record) []account {
	var accounts []account
	for _, fields := range configured {
		entry := account{strings.TrimLeft(pytext.Lower(record.Str(fields, "handle")), "@"), fields["role"]}
		known := slices.IndexFunc(accounts, func(a account) bool { return a.handle == entry.handle })
		if known < 0 {
			accounts = append(accounts, entry)
		} else {
			accounts[known] = entry
		}
	}
	return accounts
}

func (s *Sensor) Posts(
	ctx context.Context, url string, accounts []string, cursors map[string]string,
) (contracts.XScan, error) {
	if s.list.enabled() {
		return s.listPosts(ctx, accounts, cursors)
	}
	if s.token == "" {
		return contracts.XScan{}, fault.Value("APIFY_API_TOKEN is not set")
	}
	payload, err := requestBody(accounts, cursors)
	if err != nil {
		return contracts.XScan{}, err
	}
	raw, err := s.call(ctx, url, payload)
	if err != nil {
		return contracts.XScan{}, err
	}
	run, err := readRun(raw)
	if err != nil {
		return contracts.XScan{}, err
	}
	return scan(run, accounts, cursors, raw)
}

func requestBody(accounts []string, cursors map[string]string) ([]byte, error) {
	handles, known := make([]any, len(accounts)), record.Object{}
	for i, handle := range accounts {
		handles[i] = handle
		if cursor, ok := cursors[pytext.Lower(handle)]; ok {
			known = known.Set(pytext.Lower(handle), cursor)
		}
	}
	body := record.Object{{Key: "handles", Value: handles}}
	if len(known) > 0 {
		body = body.Set("cursors", known)
	}
	return record.Dumps(body, record.CanonicalStyle)
}

func (s *Sensor) call(ctx context.Context, address string, payload []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(payload))
	if err != nil {
		return nil, s.unsent(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.actor.Do(req)
	if err != nil {
		return nil, s.unsent(err)
	}
	raw, err := httpx.ReadLimited(resp, math.MaxInt64)
	if err != nil {
		return nil, s.unsent(err)
	}
	if resp.StatusCode/100 != http.StatusOK/100 {
		return nil, s.refused(resp, raw)
	}
	return raw, nil
}

func (s *Sensor) unsent(err error) error {
	classified := httpx.Classify(err)
	if errors.Is(err, context.Canceled) {
		return classified
	}
	return fault.Runtime("Apify X run request failed: %s", s.secrets.Text(classified.Error()))
}

func (s *Sensor) refused(resp *http.Response, body []byte) error {
	status := httpx.NewStatusError(resp, body)
	message := s.secrets.Text(status.Text)
	line, _, _ := strings.Cut(message, "\n")
	return &RunFailedError{
		Text: "Apify X run request failed: " + message,
		Failure: record.Record{
			"account": nil,
			"reason":  runHTTPError,
			"error":   line,
			"response": record.Record{
				"status":        resp.StatusCode,
				"reason_phrase": reasonPhrase(resp),
				"headers":       s.headers(resp.Header),
				"body":          s.secrets.Text(decoded(body)),
				"body_bytes":    len(body),
			},
		},
	}
}

func decoded(body []byte) string {
	text, err := unicode.UTF8.NewDecoder().Bytes(body)
	if err != nil {
		text = body
	}
	return string(text)
}

func reasonPhrase(resp *http.Response) string {
	if _, phrase, ok := strings.Cut(resp.Status, " "); ok {
		return phrase
	}
	return http.StatusText(resp.StatusCode)
}

func (s *Sensor) headers(received http.Header) record.Object {
	names := make([]string, 0, len(received))
	for name := range received {
		names = append(names, name)
	}
	slices.Sort(names)
	headers := make(record.Object, len(names))
	for i, name := range names {
		value := s.secrets.Text(strings.Join(received[name], ", "))
		headers[i] = record.Field{Key: strings.ToLower(name), Value: value}
	}
	return headers
}

func (s *Sensor) Check(ctx context.Context, accounts bool) ([]record.Record, error) {
	if !accounts {
		return nil, nil
	}
	results := make([]record.Record, len(s.accounts))
	for i, a := range s.accounts {
		status, err := s.embedStatus(ctx, a.handle)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			results[i] = record.Record{"handle": a.handle, "exists": nil, "error": httpx.Classify(err).Error()}
			continue
		}
		results[i] = record.Record{
			"handle":          a.handle,
			"exists":          status == http.StatusOK,
			"identity_status": "REQUIRES_OWNER_EVIDENCE",
			"role":            a.role,
		}
	}
	return results, nil
}

func (s *Sensor) embedStatus(ctx context.Context, handle string) (int, error) {
	query := url.Values{"url": {"https://x.com/" + handle}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, embedURL+"?"+query.Encode(), nil)
	if err != nil {
		return 0, err
	}
	resp, err := s.embed.Do(req)
	if err != nil {
		return 0, err
	}
	_, err = httpx.ReadLimited(resp, math.MaxInt64)
	return resp.StatusCode, err
}
