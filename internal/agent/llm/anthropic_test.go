package llm_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func countCacheControls(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 0
		if _, ok := x["cache_control"]; ok {
			n++
		}
		for _, val := range x {
			n += countCacheControls(val)
		}
		return n
	case []any:
		n := 0
		for _, val := range x {
			n += countCacheControls(val)
		}
		return n
	default:
		return 0
	}
}

func TestAnthropicMessagesMultiTurnCachingAndThinking(t *testing.T) {
	const respTurn1 = `{
		"id": "msg_01",
		"type": "message",
		"role": "assistant",
		"model": "claude-sonnet-5-6",
		"stop_reason": "tool_use",
		"content": [
			{"type": "thinking", "thinking": "check primary source", "signature": "sig_abc123"},
			{"type": "redacted_thinking", "data": "opaque_blob_99"},
			{"type": "text", "text": "Checking now."},
			{"type": "tool_use", "id": "toolu_01", "name": "fetch_page", "input": {"url": "https://example.com"}}
		],
		"usage": {
			"input_tokens": 120,
			"cache_creation_input_tokens": 4500,
			"cache_read_input_tokens": 3000,
			"output_tokens": 85
		}
	}`
	const respTurn2 = `{
		"id": "msg_02",
		"type": "message",
		"role": "assistant",
		"model": "claude-sonnet-5-6",
		"stop_reason": "max_tokens",
		"content": [{"type": "text", "text": "Partial final"}],
		"usage": {"input_tokens": 50, "cache_creation_input_tokens": 200, "cache_read_input_tokens": 7600, "output_tokens": 1024}
	}`

	tools, err := llm.Tools([]contracts.ToolSchema{
		{
			Name:        "search_web",
			Description: "Search pages",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
		},
		{
			Name:        "fetch_page",
			Description: "Fetch page",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","format":"uri"}},"required":["url"]}`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	c, s, _ := chatClient(t, llm.Config{
		Model:           "claude-sonnet-5-6",
		Protocol:        llm.ProtocolAnthropic,
		BaseURL:         "https://api.anthropic.com",
		APIKey:          "sk-ant-api03-testkey",
		SessionHeader:   "X-Session-ID",
		Headers:         map[string]string{"X-Custom": "tank"},
		ReasoningEffort: "high",
		MaxOutputTokens: 4096,
	}, reply{status: 200, body: respTurn1}, reply{status: 200, body: respTurn2})

	sysMsg := schema.SystemAgenticMessage("Be strict.")
	u1 := schema.UserAgenticMessage("Investigate news.")
	ans1, err := c.Generate(testkit.Context(t), llm.Request{
		Messages: []llm.Message{sysMsg, u1},
		Tools:    tools,
		CacheKey: "SES-ANT-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if s.urls[0] != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("url = %s", s.urls[0])
	}
	if got := s.headers[0].Get("x-api-key"); got != "sk-ant-api03-testkey" {
		t.Fatalf("x-api-key = %q", got)
	}
	if got := s.headers[0].Get("Authorization"); got != "" {
		t.Fatalf("expected empty Authorization for standard api key, got %q", got)
	}
	if got := s.headers[0].Get("anthropic-version"); got != "2023-06-01" {
		t.Fatalf("anthropic-version = %q", got)
	}
	if got := s.headers[0].Get("X-Session-ID"); got != "SES-ANT-1" {
		t.Fatalf("X-Session-ID = %q", got)
	}
	if got := s.headers[0].Get("X-Custom"); got != "tank" {
		t.Fatalf("X-Custom = %q", got)
	}

	b0 := s.bodies[0]
	if int(b0["max_tokens"].(float64)) != 12288 {
		t.Fatalf("expected max_tokens bumped to budget+4096 (12288), got %v", b0["max_tokens"])
	}
	thinking := b0["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || int(thinking["budget_tokens"].(float64)) != 8192 {
		t.Fatalf("unexpected thinking config: %v", thinking)
	}
	if strings.Contains(s.raw[0], `"format":"uri"`) {
		t.Fatalf("expected uri format stripped in anthropic input_schema")
	}
	if ans1.TokensIn == nil || *ans1.TokensIn != 7620 || ans1.TokensOut == nil || *ans1.TokensOut != 85 {
		t.Fatalf("unexpected usage: in=%v out=%v", ans1.TokensIn, ans1.TokensOut)
	}
	if ans1.Cut {
		t.Fatalf("expected Cut=false on tool_use")
	}

	tr1 := &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeUser,
		ContentBlocks: []*schema.ContentBlock{
			schema.NewContentBlock(&schema.FunctionToolResult{
				CallID: "toolu_01",
				Name:   "fetch_page",
				Content: []*schema.FunctionToolResultContentBlock{{
					Type: schema.FunctionToolResultContentBlockTypeText,
					Text: &schema.UserInputText{Text: "page body"},
				}},
			}),
		},
	}
	u2 := schema.UserAgenticMessage("Continue.")
	ans2, err := c.Generate(testkit.Context(t), llm.Request{
		Messages: []llm.Message{sysMsg, u1, ans1.Message, tr1, u2},
		Tools:    tools,
		CacheKey: "SES-ANT-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !ans2.Cut {
		t.Fatalf("expected Cut=true on stop_reason=max_tokens")
	}

	b1 := s.bodies[1]
	if total := countCacheControls(b1); total != 4 {
		t.Fatalf("expected exact 4 cache_control breakpoints, got %d in %s", total, s.raw[1])
	}
	sysBlocks := b1["system"].([]any)
	if sysBlocks[0].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected cache_control on system block")
	}
	reqTools := b1["tools"].([]any)
	if _, has := reqTools[0].(map[string]any)["cache_control"]; has {
		t.Fatalf("did not expect cache_control on non-last tool")
	}
	if reqTools[1].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected cache_control on last tool")
	}
	msgs := b1["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected coalesced 3 alternating messages (user, assistant, user), got %d: %v", len(msgs), msgs)
	}
	asstBlocks := msgs[1].(map[string]any)["content"].([]any)
	if len(asstBlocks) != 4 {
		t.Fatalf("expected thinking + redacted_thinking + text + tool_use replayed, got %d: %v", len(asstBlocks), asstBlocks)
	}
	if asstBlocks[0].(map[string]any)["type"] != "thinking" || asstBlocks[0].(map[string]any)["signature"] != "sig_abc123" {
		t.Fatalf("expected thinking block with signature preserved, got %v", asstBlocks[0])
	}
	if asstBlocks[1].(map[string]any)["type"] != "redacted_thinking" || asstBlocks[1].(map[string]any)["data"] != "opaque_blob_99" {
		t.Fatalf("expected redacted_thinking preserved, got %v", asstBlocks[1])
	}
	if _, has := asstBlocks[0].(map[string]any)["cache_control"]; has {
		t.Fatalf("thinking block must never carry cache_control")
	}
	if asstBlocks[3].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected cache_control on last block of assistant turn, got %v", asstBlocks[3])
	}
	lastUserBlocks := msgs[2].(map[string]any)["content"].([]any)
	if len(lastUserBlocks) != 2 || lastUserBlocks[0].(map[string]any)["type"] != "tool_result" || lastUserBlocks[1].(map[string]any)["type"] != "text" {
		t.Fatalf("expected coalesced tool_result + text in final user message, got %v", lastUserBlocks)
	}
	if lastUserBlocks[1].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected cache_control on final block of last user message, got %v", lastUserBlocks[1])
	}
}

func TestAnthropicOAuthCacheOffAndErrors(t *testing.T) {
	const okBody = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}`

	c, s, _ := chatClient(t, llm.Config{
		Model:        "claude-haiku-5-5",
		Protocol:     llm.ProtocolAnthropic,
		BaseURL:      "https://bifrost.vkusvill.ru/anthropic/v1",
		APIKey:       "sk-ant-oat01-oauth-token",
		CacheControl: "off",
	}, reply{status: 200, body: okBody})

	if _, err := c.Generate(testkit.Context(t), hello()); err != nil {
		t.Fatal(err)
	}
	if s.urls[0] != "https://bifrost.vkusvill.ru/anthropic/v1/messages" {
		t.Fatalf("url = %s", s.urls[0])
	}
	if got := s.headers[0].Get("Authorization"); got != "Bearer sk-ant-oat01-oauth-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := s.headers[0].Get("x-api-key"); got != "" {
		t.Fatalf("expected empty x-api-key for oauth token, got %q", got)
	}
	if countCacheControls(s.bodies[0]) != 0 {
		t.Fatalf("expected 0 cache_control markers when CacheControl=off")
	}

	cRetry, _, waiting := chatClient(t, llm.Config{
		Model:    "claude-sonnet-5-6",
		Protocol: llm.ProtocolAnthropic,
		BaseURL:  "https://api.anthropic.com/v1/messages",
		APIKey:   "sk-ant-api03-k",
	},
		reply{status: 529, body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`},
		reply{status: 200, body: okBody},
	)
	if _, err := cRetry.Generate(testkit.Context(t), hello()); err != nil {
		t.Fatal(err)
	}
	if len(waiting.waits) != 1 {
		t.Fatalf("expected 1 retry wait on 529 overloaded_error, got %v", waiting.waits)
	}

	cOver, _, _ := chatClient(t, llm.Config{
		Model:    "claude-sonnet-5-6",
		Protocol: llm.ProtocolAnthropic,
		BaseURL:  "https://api.anthropic.com/v1/messages",
		APIKey:   "sk-ant-api03-k",
	}, reply{status: 400, body: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`})
	_, err := cOver.Generate(testkit.Context(t), hello())
	if !llm.Overflowed(err) {
		t.Fatalf("expected Overflowed=true on Anthropic prompt is too long, got %v", err)
	}
}
