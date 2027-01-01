package codexgw

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	route           = "/v1/responses"
	maxRequestBytes = 32 * 1024 * 1024
)

var (
	rateHeader     = regexp.MustCompile(`^x-codex-(?:[a-z0-9-]+-)?(?:primary|secondary)-(?:used-percent|window-minutes|reset-at)$`)
	percent        = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9]{1,4})?$`)
	allowedHeaders = []string{
		"content-type",
		"retry-after",
		"retry-after-ms",
		"x-ms-retry-after-ms",
		"x-request-id",
		"x-codex-turn-state",
		"x-ratelimit-limit-requests",
		"x-ratelimit-limit-tokens",
		"x-ratelimit-remaining-requests",
		"x-ratelimit-remaining-tokens",
		"x-ratelimit-reset-requests",
		"x-ratelimit-reset-tokens",
	}
)

type reply struct {
	status int
	header http.Header
	body   io.ReadCloser
	length int64
}

func fixed(status int, header http.Header, body []byte) *reply {
	header.Set("Content-Length", strconv.Itoa(len(body)))
	return &reply{status: status, header: header, body: io.NopCloser(bytes.NewReader(body)), length: int64(len(body))}
}

func plain(status int, text string) *reply {
	return fixed(status, http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, []byte(text))
}

func notFound() *reply { return plain(http.StatusNotFound, "404: Not Found") }

func wrongMethod() *reply {
	answer := plain(http.StatusMethodNotAllowed, "405: Method Not Allowed")
	answer.header.Set("Allow", http.MethodPost)
	return answer
}

func (g *Gateway) serve(w http.ResponseWriter, r *http.Request) {
	var answer *reply
	unread := true
	switch {
	case r.URL.Path != route:
		answer = notFound()
	case r.Method != http.MethodPost:
		answer = wrongMethod()
	case !g.authorized(r.Header.Values("Authorization")):
		answer = envelope(errUnauthorized)
	default:
		unread = false
		var err error
		if answer, err = g.respond(r.Context(), r.Body); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if unread {
		answer.header.Set("Connection", "close")
	}
	if err := forward(w, answer); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func (g *Gateway) authorized(supplied []string) bool {
	return g.key != "" && len(supplied) == 1 &&
		subtle.ConstantTimeCompare([]byte(supplied[0]), []byte("Bearer "+g.key)) == 1
}

func forward(w http.ResponseWriter, answer *reply) error {
	defer func() { _ = answer.body.Close() }()
	control := http.NewResponseController(w)
	for name, values := range answer.header {
		w.Header()[name] = values
	}
	w.WriteHeader(answer.status)
	buffer := make([]byte, 32*1024)
	for {
		if err := control.Flush(); err != nil {
			return err
		}
		n, err := answer.body.Read(buffer)
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type inProcess struct{ gateway *Gateway }

func (g *Gateway) RoundTripper() http.RoundTripper { return inProcess{g} }

func (t inProcess) RoundTrip(req *http.Request) (*http.Response, error) {
	body := req.Body
	if body == nil {
		body = http.NoBody
	}
	defer func() { _ = body.Close() }()
	var answer *reply
	switch {
	case !strings.HasSuffix(req.URL.Path, "/responses"):
		answer = notFound()
	case req.Method != http.MethodPost:
		answer = wrongMethod()
	default:
		var err error
		if answer, err = t.gateway.respond(req.Context(), body); err != nil {
			return nil, err
		}
	}
	return &http.Response{
		Status:     fmt.Sprintf("%d %s", answer.status, http.StatusText(answer.status)),
		StatusCode: answer.status,
		Proto:      "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: answer.header, Body: answer.body, ContentLength: answer.length, Request: req,
	}, nil
}

func (g *Gateway) respond(ctx context.Context, body io.Reader) (*reply, error) {
	var answer *reply
	err := g.guard(func() (err error) {
		answer, err = g.answer(ctx, body)
		return err
	})
	if err == nil {
		return answer, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var known *gatewayError
	switch {
	case errors.As(err, &known):
		g.warn("Codex gateway request failed: code=%s status=%d", known.code, known.status)
	case httpx.IsHTTPError(err):
		g.warn("Codex upstream unavailable: %s", fault.KindOf(httpx.Classify(err)))
		known = errUnavailable
	default:
		g.warn("Codex gateway failed: %s", fault.KindOf(err))
		known = errFailed
	}
	return envelope(known), nil
}

func (g *Gateway) answer(ctx context.Context, body io.Reader) (*reply, error) {
	original, err := readRequest(body)
	if err != nil {
		return nil, err
	}
	translated, err := translateFor(original, g.allowedModel)
	if err != nil {
		return nil, err
	}
	upstream, err := g.send(ctx, translated)
	if err != nil {
		return nil, err
	}
	if upstream.StatusCode >= 300 && upstream.StatusCode < 400 {
		g.closeBody(upstream.Body)
		return nil, errRedirect
	}
	header := g.responseHeaders(upstream.Header)
	stream, _ := original.Get("stream")
	if stream != true && upstream.StatusCode >= 200 && upstream.StatusCode < 300 {
		defer g.closeBody(upstream.Body)
		return g.collect(upstream.Body, header)
	}
	if header.Get("Content-Type") == "" {
		header.Set("Content-Type", "application/octet-stream")
	}
	return &reply{status: upstream.StatusCode, header: header, body: g.stream(ctx, upstream.Body), length: -1}, nil
}

func readRequest(body io.Reader) (record.Object, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxRequestBytes+1))
	switch {
	case len(raw) > maxRequestBytes:
		return nil, fault.Wrap("HTTPRequestEntityTooLarge", nil, "Request Entity Too Large")
	case err != nil:
		return nil, fault.Wrap("RequestPayloadError", err, "Request body was not received")
	}
	value, err := decodeText(raw)
	if err != nil {
		if fault.IsRefusal(err) {
			return nil, errJSON
		}
		return nil, err
	}
	original, ok := value.(record.Object)
	if !ok {
		return nil, errJSON
	}
	return original, nil
}

func promptCacheSessionHeader(translated record.Object) string {
	raw, ok := translated.Get("prompt_cache_key")
	if !ok {
		return ""
	}
	key, ok := raw.(string)
	if !ok {
		return ""
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 256 || strings.ContainsAny(key, "\r\n") {
		return ""
	}
	return key
}

func (g *Gateway) send(ctx context.Context, translated record.Object) (*http.Response, error) {
	sessionKey := promptCacheSessionHeader(translated)
	if g.upstreamURL != "" {
		body, err := record.Dumps(translated, record.Style{Compact: true})
		if err != nil {
			return nil, err
		}
		headers := http.Header{
			"Authorization": {"Bearer " + g.upstreamKey},
			"Content-Type":  {"application/json"},
			"Accept":        {"text/event-stream"},
			"User-Agent":    {"tank-codex-gateway/0.1"},
		}
		if sessionKey != "" {
			headers.Set("Session_id", sessionKey)
			headers.Set("Conversation_id", sessionKey)
		}
		started := g.clock.Mono()
		upstream, err := post(ctx, g.model, g.upstreamURL, headers, body)
		if err != nil {
			return nil, err
		}
		g.logUpstream(ctx, upstream, g.clock.Mono()-started, 1)
		return upstream, nil
	}
	current, err := g.credentials(ctx, nil)
	if err != nil {
		return nil, err
	}
	body, err := record.Dumps(translated, record.Style{Compact: true})
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		headers := http.Header{
			"Authorization":      {"Bearer " + current.access},
			"ChatGPT-Account-ID": {current.account},
			"Content-Type":       {"application/json"},
			"Accept":             {"text/event-stream"},
			"User-Agent":         {"tank-codex-gateway/0.1"},
			"originator":         {"codex_cli_rs"},
		}
		if sessionKey != "" {
			headers.Set("Session_id", sessionKey)
			headers.Set("Conversation_id", sessionKey)
		}
		started := g.clock.Mono()
		upstream, err := post(ctx, g.model, responsesURL, headers, body)
		if err != nil {
			return nil, err
		}
		g.logUpstream(ctx, upstream, g.clock.Mono()-started, attempt)
		if upstream.StatusCode != http.StatusUnauthorized || attempt > 1 {
			return upstream, nil
		}
		g.closeBody(upstream.Body)
		if current, err = g.credentials(ctx, current); err != nil {
			return nil, err
		}
	}
}

func (g *Gateway) responseHeaders(upstream http.Header) http.Header {
	result := http.Header{"Cache-Control": {"no-store"}}
	var hop []string
	for _, token := range strings.Split(strings.Join(upstream.Values("Connection"), ","), ",") {
		hop = append(hop, strings.ToLower(strings.TrimSpace(token)))
	}
	for name, values := range upstream {
		lower := strings.ToLower(name)
		if slices.Contains(hop, lower) || !slices.Contains(allowedHeaders, lower) && !rateHeader.MatchString(lower) {
			continue
		}
		value := (&redactor{secrets: g.secrets}).feed([]byte(strings.Join(values, ", ")), true)
		result.Set(name, string(value))
	}
	return result
}

func (g *Gateway) logUpstream(ctx context.Context, upstream *http.Response, latency time.Duration, attempt int) {
	var usage []string
	for name, values := range upstream.Header {
		lower := strings.ToLower(name)
		window, isUsage := strings.CutSuffix(strings.TrimPrefix(lower, "x-codex-"), "-used-percent")
		value := strings.Join(values, ", ")
		if isUsage && rateHeader.MatchString(lower) && percent.MatchString(value) {
			usage = append(usage, window+"="+value)
		}
	}
	slices.Sort(usage)
	if len(usage) == 0 {
		usage = []string{"-"}
	}
	level := slog.LevelInfo
	if upstream.StatusCode >= 400 {
		level = slog.LevelWarn
	}
	g.log.Log(ctx, level, fmt.Sprintf(
		"Codex upstream response: status=%d latency_ms=%d attempt=%d used_percent=%s",
		upstream.StatusCode, int64(math.RoundToEven(latency.Seconds()*1000)), attempt, strings.Join(usage, ",")))
}
