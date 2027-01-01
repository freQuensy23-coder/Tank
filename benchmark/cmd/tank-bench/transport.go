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
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

const (
	hostHeader = "X-Tank-Target-Host"
	codexHost  = "chatgpt.com"
	loginHost  = "auth.openai.com"
	ownLogin   = "codex"
)

type worldTransportConfig struct {
	WorldAddr    string
	LLMURL       string
	LLMKey       string
	LLMModel     string
	DirectLLMURL string
	LLMLogDir    string
	Clock        tank.Clock
	Direct       *http.Transport
}

type worldTransport struct {
	addr           string
	llmURL         string
	llmKey         string
	llmModel       string
	directHost     string
	directPathPref string
	llmLog         string
	clock          tank.Clock
	direct         *http.Transport
	llmSeq         atomic.Int64
}

func newWorldTransport(cfg worldTransportConfig) http.RoundTripper {
	direct := cfg.Direct
	if direct == nil {
		direct = &http.Transport{MaxIdleConns: 64, IdleConnTimeout: 90 * time.Second}
	}
	if cfg.LLMLogDir != "" {
		_ = os.MkdirAll(cfg.LLMLogDir, 0o700)
	}
	var directHost, directPref string
	if cfg.DirectLLMURL != "" {
		if u, err := url.Parse(cfg.DirectLLMURL); err == nil && u.Host != "" {
			directHost = u.Host
			directPref = strings.TrimRight(u.Path, "/")
		}
	}
	return &worldTransport{
		addr:           cfg.WorldAddr,
		llmURL:         cfg.LLMURL,
		llmKey:         cfg.LLMKey,
		llmModel:       cfg.LLMModel,
		directHost:     directHost,
		directPathPref: directPref,
		llmLog:         cfg.LLMLogDir,
		clock:          cfg.Clock,
		direct:         direct,
	}
}

func (r *worldTransport) matchesDirectLLM(req *http.Request) bool {
	if r.directHost == "" || req.URL.Host != r.directHost {
		return false
	}
	if r.directPathPref == "" {
		return true
	}
	return strings.HasPrefix(req.URL.Path, r.directPathPref)
}

func (r *worldTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == codexHost {
		return r.forwardCodexLLM(req)
	}
	if r.matchesDirectLLM(req) {
		return r.forwardDirectLLM(req)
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

func (r *worldTransport) forwardDirectLLM(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()

	seq := r.llmSeq.Add(1)
	started := r.clock.Now()
	if r.llmLog != "" {
		_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-request.json", seq)), raw, 0o600)
	}

	fwd := req.Clone(req.Context())
	fwd.Body = io.NopCloser(bytes.NewReader(raw))
	fwd.ContentLength = int64(len(raw))
	resp, err := r.direct.RoundTrip(fwd)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}

	elapsed := r.clock.Now().Sub(started)
	if r.llmLog != "" {
		r.recordLLMResponse(seq, resp.StatusCode, elapsed, body)
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Request = req
	return resp, nil
}

func (r *worldTransport) forwardCodexLLM(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()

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
	started := r.clock.Now()
	if r.llmLog != "" {
		_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-request.json", seq)), raw, 0o600)
	}

	target := r.llmURL
	if target == ownLogin {
		target = req.URL.String()
	}
	if target == "" {
		return nil, errors.New("TANK_BENCH_LLM_URL must be set (or 'codex')")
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
				if !r.sleep(req.Context(), 2*time.Second) {
					return nil, req.Context().Err()
				}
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
				if !r.sleep(req.Context(), 2*time.Second) {
					return nil, req.Context().Err()
				}
				continue
			}
			return nil, err
		}
		if resp.StatusCode >= 500 && attempt == 1 && req.Context().Err() == nil {
			if !r.sleep(req.Context(), 2*time.Second) {
				return nil, req.Context().Err()
			}
			continue
		}
		lastErr = nil
		break
	}
	if lastErr != nil {
		return nil, lastErr
	}

	elapsed := r.clock.Now().Sub(started)
	if r.llmLog != "" {
		r.recordLLMResponse(seq, resp.StatusCode, elapsed, body)
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Request = req
	return resp, nil
}

func (r *worldTransport) sleep(ctx context.Context, d time.Duration) bool {
	return r.clock.Sleep(ctx, d) == nil
}

func (r *worldTransport) recordLLMResponse(seq int64, status int, elapsed time.Duration, body []byte) {
	parsed := extractLastSSEResponse(body)
	if parsed != nil {
		r.writeSummary(seq, status, elapsed, parsed, extractResponsesTools(parsed), parsed["usage"], parsed["status"])
		return
	}
	var obj map[string]any
	if status == http.StatusOK && json.Unmarshal(body, &obj) == nil {
		if _, isChat := obj["choices"]; isChat {
			r.writeSummary(seq, status, elapsed, obj, extractChatTools(obj), normalizeChatUsage(obj["usage"]), extractChatFinish(obj))
			return
		}
		if _, isResp := obj["output"]; isResp {
			r.writeSummary(seq, status, elapsed, obj, extractResponsesTools(obj), obj["usage"], obj["status"])
			return
		}
		if obj["type"] == "message" {
			r.writeSummary(seq, status, elapsed, obj, extractAnthropicTools(obj), normalizeAnthropicUsage(obj["usage"]), obj["stop_reason"])
			return
		}
	}
	_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-response-%d.txt", seq, status)), body, 0o600)
}

func (r *worldTransport) writeSummary(seq int64, status int, elapsed time.Duration, parsed map[string]any, tools []string, usage any, respStatus any) {
	if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(r.llmLog, fmt.Sprintf("%03d-response.json", seq)), pretty, 0o600)
	}
	summary := map[string]any{
		"seq":         seq,
		"ts":          r.clock.Now().UTC().Format(time.RFC3339Nano),
		"status":      status,
		"elapsed_ms":  elapsed.Milliseconds(),
		"model":       parsed["model"],
		"usage":       usage,
		"resp_status": respStatus,
		"tool_calls":  tools,
	}
	if line, err := json.Marshal(summary); err == nil {
		f, err := os.OpenFile(filepath.Join(r.llmLog, "llm_calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
}

func extractResponsesTools(parsed map[string]any) []string {
	var tools []string
	if outputs, ok := parsed["output"].([]any); ok {
		for _, o := range outputs {
			if m, ok := o.(map[string]any); ok && m["type"] == "function_call" {
				if name, ok := m["name"].(string); ok {
					tools = append(tools, name)
				}
			}
		}
	}
	return tools
}

func extractChatTools(parsed map[string]any) []string {
	var tools []string
	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		return tools
	}
	c0, _ := choices[0].(map[string]any)
	msg, _ := c0["message"].(map[string]any)
	tcs, _ := msg["tool_calls"].([]any)
	for _, raw := range tcs {
		tc, _ := raw.(map[string]any)
		fn, _ := tc["function"].(map[string]any)
		if name, ok := fn["name"].(string); ok && name != "" {
			tools = append(tools, name)
		}
	}
	return tools
}

func extractChatFinish(parsed map[string]any) any {
	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	c0, _ := choices[0].(map[string]any)
	return c0["finish_reason"]
}

func extractAnthropicTools(parsed map[string]any) []string {
	var tools []string
	blocks, _ := parsed["content"].([]any)
	for _, raw := range blocks {
		blk, _ := raw.(map[string]any)
		if blk["type"] == "tool_use" {
			if name, ok := blk["name"].(string); ok && name != "" {
				tools = append(tools, name)
			}
		}
	}
	return tools
}

func numVal(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func normalizeAnthropicUsage(raw any) any {
	u, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	baseIn := numVal(u["input_tokens"])
	cacheCreate := numVal(u["cache_creation_input_tokens"])
	cacheRead := numVal(u["cache_read_input_tokens"])
	outTok := numVal(u["output_tokens"])
	totalIn := baseIn + cacheCreate + cacheRead
	out := map[string]any{
		"input_tokens":  totalIn,
		"output_tokens": outTok,
		"total_tokens":  totalIn + outTok,
		"input_tokens_details": map[string]any{
			"cached_tokens":         cacheRead,
			"cache_creation_tokens": cacheCreate,
		},
	}
	return out
}

func normalizeChatUsage(raw any) any {
	u, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	out := map[string]any{
		"input_tokens":  u["prompt_tokens"],
		"output_tokens": u["completion_tokens"],
		"total_tokens":  u["total_tokens"],
	}
	if ptd, ok := u["prompt_tokens_details"]; ok {
		out["input_tokens_details"] = ptd
	} else if u["cache_read_input_tokens"] != nil || u["cache_creation_input_tokens"] != nil {
		out["input_tokens_details"] = map[string]any{
			"cached_tokens":         numVal(u["cache_read_input_tokens"]),
			"cache_creation_tokens": numVal(u["cache_creation_input_tokens"]),
		}
	}
	if ctd, ok := u["completion_tokens_details"]; ok {
		out["output_tokens_details"] = ctd
	}
	return out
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
