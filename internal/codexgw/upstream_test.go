package codexgw

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	upstreamURL = "http://broker.invalid/acc/dima/v1/responses"
	upstreamKey = "FAKE-broker"
)

func newUpstreamRig(t *testing.T, url, key string, transport http.RoundTripper) *rig {
	t.Helper()
	directory := t.TempDir()
	r := &rig{t: t, path: filepath.Join(directory, "FAKE-auth.json"), log: &logLines{}}
	r.clock = clock.NewFake(testkit.Now().Add(123456000))
	gen, err := config.NewTestGeneration(config.Settings{
		GatewayHost: "127.0.0.1", GatewayKey: config.Secret(testKey), CodexAuthPath: r.path,
		CodexUpstreamURL: url, CodexUpstreamKey: config.Secret(key),
	}, nil, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	r.gateway, err = New(Deps{Gen: gen, Clock: r.clock, Log: slog.New(r.log), Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPort_test_upstream_uses_broker_without_auth_file(t *testing.T) {
	seen := make(chan *http.Request, 1)
	transport := testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen <- req
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(created))}, nil
	})
	r := newUpstreamRig(t, upstreamURL, upstreamKey, transport)
	s := start(t, r)
	response, err := s.post(t.Context(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	req := <-seen
	if req.URL.String() != upstreamURL {
		t.Errorf("upstream url = %s", req.URL)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer "+upstreamKey {
		t.Errorf("authorization = %q", got)
	}
	if got := req.Header.Get("ChatGPT-Account-ID"); got != "" {
		t.Errorf("unexpected account header %q", got)
	}
}

func TestPort_test_upstream_requires_http_url_and_key(t *testing.T) {
	for _, tc := range []struct{ url, key string }{
		{"ftp://broker.invalid/x", upstreamKey},
		{"http://broker.invalid/x", ""},
	} {
		r := newUpstreamRig(t, tc.url, tc.key, untouched(t))
		if err := r.gateway.Preflight(t.Context()); err == nil {
			t.Errorf("preflight accepted url=%q key=%q", tc.url, tc.key)
		}
	}
}

func TestAnErrorEventOfABusyServerIsAnOutage(t *testing.T) {
	for event, want := range map[string]error{
		`{"type":"error","code":"server_error"}`:                      errUnavailable,
		`{"type":"error","error":{"code":"rate_limit_exceeded"}}`:     errUnavailable,
		`{"type":"error","code":"invalid_prompt"}`:                    errStreamFailed,
		`{"type":"error","error":{"message":"without a code"}}`:       errStreamFailed,
		`{"type":"error","error":null,"code":"server_is_overloaded"}`: errUnavailable,
	} {
		if _, err := terminal("event: error\ndata: " + event); err != want {
			t.Errorf("%s: got %v, want %v", event, err, want)
		}
	}
}

func TestUpstreamForwardsPromptCacheKeyAsStickySessionHeaders(t *testing.T) {
	seen := make(chan *http.Request, 1)
	transport := testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen <- req
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Type":       {"text/event-stream"},
				"X-Codex-Turn-State": {"sticky-turn-xyz"},
			},
			Body: io.NopCloser(strings.NewReader(created)),
		}, nil
	})
	r := newUpstreamRig(t, upstreamURL, upstreamKey, transport)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://codex.internal/v1/responses",
		strings.NewReader(`{"model":"gpt-6.1-sol","prompt_cache_key":"SES-CACHE-42","input":"hi","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := r.gateway.RoundTripper().RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	got := <-seen
	if got.Header.Get("Session_id") != "SES-CACHE-42" || got.Header.Get("Conversation_id") != "SES-CACHE-42" {
		t.Fatalf("expected Session_id and Conversation_id derived from prompt_cache_key, got %v", got.Header)
	}
	if resp.Header.Get("X-Codex-Turn-State") != "sticky-turn-xyz" {
		t.Fatalf("expected X-Codex-Turn-State forwarded in response, got %q", resp.Header.Get("X-Codex-Turn-State"))
	}
}
