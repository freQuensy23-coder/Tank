package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/cli"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
)

const (
	worldEnv    = "TANK_BENCH_WORLD"
	marketEnv   = "TANK_BENCH_MARKET"
	sandboxEnv  = "TANK_BENCH_SANDBOX_NAME"
	llmURLEnv   = "TANK_BENCH_LLM_URL"
	llmKeyEnv   = "TANK_BENCH_LLM_KEY"
	llmModelEnv = "TANK_BENCH_MODEL"
	llmLogEnv   = "TANK_BENCH_LLM_LOG_DIR"
	shiftEnv    = "TANK_BENCH_CLOCK_SHIFT_S"
	hostHeader  = "X-Tank-Target-Host"
	codexHost   = "chatgpt.com"
	loginHost   = "auth.openai.com"
	ownLogin    = "codex"
)

type worldTransport struct {
	addr     string
	llmURL   string
	llmKey   string
	llmModel string
	llmLog   string
	direct   *http.Transport
	llmSeq   atomic.Int64
}

func (r *worldTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == codexHost {
		return r.forwardLLM(req)
	}
	if req.URL.Host == loginHost {
		return nil, errors.New("the bench never renews a Codex login: run codex once and start again")
	}
	routed := req.Clone(req.Context())
	routed.Header.Set(hostHeader, req.URL.Host)
	routed.Header.Set("X-Tank-Target-Scheme", req.URL.Scheme)
	routed.Header.Set("X-Tank-Caller", "tank")
	routed.URL.Scheme = "http"
	routed.URL.Host = r.addr
	routed.Host = r.addr
	resp, err := r.direct.RoundTrip(routed)
	if err == nil {
		resp.Request = req
	}
	return resp, err
}

func (r *worldTransport) forwardLLM(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()

	// Optionally override model ID
	if r.llmModel != "" {
		var payload map[string]any
		if json.Unmarshal(raw, &payload) == nil {
			payload["model"] = r.llmModel
			if encoded, mErr := json.Marshal(payload); mErr == nil {
				raw = encoded
			}
		}
	}

	seq := r.llmSeq.Add(1)
	started := time.Now()
	if r.llmLog != "" {
		_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-request.json", seq)), raw, 0o600)
	}

	target := r.llmURL
	if target == ownLogin {
		target = req.URL.String()
	}
	if target == "" {
		target = "http://127.0.0.1:18899/acc/dek/v1/responses"
	}

	var resp *http.Response
	var body []byte
	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		callCtx, cancel := context.WithTimeout(req.Context(), 300*time.Second)
		fwd, err := http.NewRequestWithContext(callCtx, http.MethodPost, target, bytes.NewReader(raw))
		if err != nil {
			cancel()
			return nil, err
		}
		fwd.Header.Set("Content-Type", "application/json")
		fwd.Header.Set("Accept", "text/event-stream")
		if r.llmURL == ownLogin {
			fwd.Header = req.Header.Clone()
		} else if r.llmKey != "" {
			fwd.Header.Set("Authorization", "Bearer "+r.llmKey)
		}

		resp, err = r.direct.RoundTrip(fwd)
		if err != nil {
			cancel()
			lastErr = err
			if attempt == 1 && req.Context().Err() == nil {
				time.Sleep(2 * time.Second)
				continue
			}
			return nil, err
		}
		body, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		if err != nil {
			lastErr = err
			if attempt == 1 && req.Context().Err() == nil {
				time.Sleep(2 * time.Second)
				continue
			}
			return nil, err
		}
		if resp.StatusCode >= 500 && attempt == 1 && req.Context().Err() == nil {
			time.Sleep(2 * time.Second)
			continue
		}
		lastErr = nil
		break
	}
	if lastErr != nil {
		return nil, lastErr
	}

	elapsed := time.Since(started)
	if r.llmLog != "" {
		r.recordLLMResponse(seq, resp.StatusCode, elapsed, body)
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Request = req
	return resp, nil
}

func (r *worldTransport) recordLLMResponse(seq int64, status int, elapsed time.Duration, body []byte) {
	parsed := extractLastSSEResponse(body)
	if parsed != nil {
		if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-response.json", seq)), pretty, 0o600)
		}
		summary := map[string]any{
			"seq":         seq,
			"ts":          time.Now().UTC().Format(time.RFC3339Nano),
			"status":      status,
			"elapsed_ms":  elapsed.Milliseconds(),
			"model":       parsed["model"],
			"usage":       parsed["usage"],
			"resp_status": parsed["status"],
		}
		var tools []string
		if outputs, ok := parsed["output"].([]any); ok {
			for _, o := range outputs {
				if m, ok := o.(map[string]any); ok {
					if m["type"] == "function_call" {
						if name, ok := m["name"].(string); ok {
							tools = append(tools, name)
						}
					}
				}
			}
		}
		summary["tool_calls"] = tools
		if line, err := json.Marshal(summary); err == nil {
			f, err := os.OpenFile(filepath.Join(r.llmLog, "llm_calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.Write(append(line, '\n'))
				_ = f.Close()
			}
		}
	} else {
		_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-response-%d.txt", seq, status)), body, 0o600)
	}
}

func extractLastSSEResponse(body []byte) map[string]any {
	var found map[string]any
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64*1024), 64<<20)
	var items []any
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		if ev["type"] == "response.output_item.done" {
			items = append(items, ev["item"])
		}
		if resp, ok := ev["response"].(map[string]any); ok && slices.Contains(
			[]any{"response.completed", "response.incomplete", "response.failed"}, ev["type"],
		) {
			found = resp
		}
	}
	if found != nil {
		if existing, ok := found["output"].([]any); !ok || len(existing) == 0 {
			found["output"] = items
		}
	}
	return found
}

type shiftedClock struct {
	clock.System
	shift time.Duration
}

func (c shiftedClock) Now() time.Time { return c.System.Now().Add(c.shift) }

func worldClock() (clock.Clock, error) {
	given := os.Getenv(shiftEnv)
	if given == "" {
		return clock.System{}, nil
	}
	seconds, err := strconv.ParseInt(given, 10, 64)
	return shiftedClock{shift: time.Duration(seconds) * time.Second}, err
}

type stubResolver struct{}

func (stubResolver) LookupHost(context.Context, string) ([]string, error) {
	return []string{"198.51.100.1"}, nil
}

func main() {
	addr := os.Getenv(worldEnv)
	if addr == "" {
		os.Stderr.WriteString("TANK_BENCH_WORLD must be set\n")
		os.Exit(2)
	}
	world, err := worldClock()
	if err != nil {
		os.Stderr.WriteString(shiftEnv + " must be a number of seconds\n")
		os.Exit(2)
	}
	llmLog := os.Getenv(llmLogEnv)
	if llmLog != "" {
		_ = os.MkdirAll(llmLog, 0o700)
	}
	transport := &worldTransport{
		addr:     addr,
		llmURL:   os.Getenv(llmURLEnv),
		llmKey:   os.Getenv(llmKeyEnv),
		llmModel: os.Getenv(llmModelEnv),
		llmLog:   llmLog,
		direct:   &http.Transport{MaxIdleConns: 64, IdleConnTimeout: 90 * time.Second},
	}
	sandboxName := os.Getenv(sandboxEnv)
	if sandboxName == "" {
		sandboxName = "tank-sandbox"
	}
	options := app.Options{
		Environment:    config.Environ(),
		Clock:          world,
		Transport:      transport,
		MarketDatabase: os.Getenv(marketEnv),
		SandboxName:    sandboxName,
		Capture: captureclient.Deps{
			Resolver:  stubResolver{},
			Transport: transport,
		},
	}
	os.Exit(cli.Main(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, options))
}
