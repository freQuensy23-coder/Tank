package llm_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func chatClient(t *testing.T, cfg llm.Config, replies ...reply) (*llm.Client, *script, *patient) {
	t.Helper()
	s, waiting := &script{replies: replies}, &patient{Fake: testkit.Clock()}
	c, err := llm.New(context.Background(), llm.Deps{
		Config:    cfg,
		Transport: s,
		Clock:     waiting,
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, s, waiting
}

func TestChatCompletionsMultiTurnAndEffort(t *testing.T) {
	cfg := llm.Config{
		Model:           "mistral-5-flash",
		Protocol:        llm.ProtocolChatCompletions,
		BaseURL:         "http://127.0.0.1:19005/v1",
		APIKey:          "tok_secret_123",
		SessionHeader:   "X-Session-ID",
		Headers:         map[string]string{"X-Custom": "tank-test"},
		ReasoningEffort: "low",
		MaxOutputTokens: 65536,
	}
	const replyBody = `{
		"id": "chatcmpl-1",
		"object": "chat.completion",
		"model": "mistral-5-flash",
		"choices": [{
			"index": 0,
			"finish_reason": "tool_calls",
			"message": {
				"role": "assistant",
				"reasoning_content": "checking the source first",
				"content": "Looking it up.",
				"tool_calls": [{
					"id": "M8ORibdfh",
					"type": "function",
					"function": {"name": "fetch_page", "arguments": "{\"url\":\"https://example.com\"}"}
				}]
			}
		}],
		"usage": {"prompt_tokens": 310, "completion_tokens": 42, "total_tokens": 352}
	}`

	c, s, _ := chatClient(t, cfg, reply{status: 200, body: replyBody})
	tools, err := llm.Tools([]contracts.ToolSchema{{
		Name:        "fetch_page",
		Description: "Read a page",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","format":"uri"}},"required":["url"]}`),
	}})
	if err != nil {
		t.Fatal(err)
	}

	prevAssistant := &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeAssistant,
		ContentBlocks: []*schema.ContentBlock{
			schema.NewContentBlock(&schema.Reasoning{Text: "initial thought"}),
			schema.NewContentBlock(&schema.FunctionToolCall{CallID: "abc123456", Name: "get_item", Arguments: `{}`}),
		},
	}
	toolResult := &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeUser,
		ContentBlocks: []*schema.ContentBlock{
			schema.NewContentBlock(&schema.FunctionToolResult{
				CallID: "abc123456",
				Name:   "get_item",
				Content: []*schema.FunctionToolResultContentBlock{{
					Type: schema.FunctionToolResultContentBlockTypeText,
					Text: &schema.UserInputText{Text: `{"title":"Breaking"}`},
				}},
			}),
		},
	}

	ans, err := c.Generate(testkit.Context(t), llm.Request{
		Messages: []llm.Message{
			schema.SystemAgenticMessage("Be strict."),
			schema.UserAgenticMessage("Investigate."),
			prevAssistant,
			toolResult,
		},
		Tools:    tools,
		CacheKey: "SES-99",
		Effort:   "max",
	})
	if err != nil {
		t.Fatal(err)
	}

	if s.urls[0] != "http://127.0.0.1:19005/v1/chat/completions" {
		t.Fatalf("url = %s", s.urls[0])
	}
	if got := s.headers[0].Get("Authorization"); got != "Bearer tok_secret_123" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := s.headers[0].Get("X-Session-ID"); got != "SES-99" {
		t.Fatalf("X-Session-ID = %q", got)
	}
	if got := s.headers[0].Get("X-Custom"); got != "tank-test" {
		t.Fatalf("X-Custom = %q", got)
	}

	body := s.bodies[0]
	if body["model"] != "mistral-5-flash" || body["reasoning_effort"] != "max" || body["stream"] != false {
		t.Fatalf("unexpected request body: model=%v effort=%v stream=%v", body["model"], body["reasoning_effort"], body["stream"])
	}
	if int(body["max_tokens"].(float64)) != 65536 {
		t.Fatalf("max_tokens = %v, want unclamped 65536", body["max_tokens"])
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d: %v", len(msgs), msgs)
	}
	if msgs[3].(map[string]any)["role"] != "tool" || msgs[3].(map[string]any)["tool_call_id"] != "abc123456" {
		t.Fatalf("unexpected tool message: %v", msgs[3])
	}
	if strings.Contains(s.raw[0], `"format":"uri"`) {
		t.Fatalf("expected uri format to be stripped for chat_completions tool schema")
	}

	if ans.Cut {
		t.Fatalf("expected Cut=false")
	}
	if ans.TokensIn == nil || *ans.TokensIn != 310 || ans.TokensOut == nil || *ans.TokensOut != 42 {
		t.Fatalf("unexpected usage: in=%v out=%v", ans.TokensIn, ans.TokensOut)
	}
	var gotReason, gotText, gotToolID, gotToolName string
	for _, b := range ans.Message.ContentBlocks {
		if b.Reasoning != nil {
			gotReason = b.Reasoning.Text
		}
		if b.AssistantGenText != nil {
			gotText = b.AssistantGenText.Text
		}
		if b.FunctionToolCall != nil {
			gotToolID, gotToolName = b.FunctionToolCall.CallID, b.FunctionToolCall.Name
		}
	}
	if gotReason != "checking the source first" || gotText != "Looking it up." || gotToolID != "M8ORibdfh" || gotToolName != "fetch_page" {
		t.Fatalf("unexpected blocks: reason=%q text=%q tool=%s/%s", gotReason, gotText, gotToolID, gotToolName)
	}
}

func TestChatCompletionsOmitsUnsetFields(t *testing.T) {
	const okBody = `{"id":"c1","model":"mistral-5-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	c, s, _ := chatClient(t, llm.Config{
		Model:             "mistral-5-flash",
		Protocol:          llm.ProtocolChatCompletions,
		BaseURL:           "http://127.0.0.1:19005/v1",
		PreserveReasoning: true,
	}, reply{status: 200, body: okBody})

	prevAssistant := &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeAssistant,
		ContentBlocks: []*schema.ContentBlock{
			schema.NewContentBlock(&schema.Reasoning{Text: "kept thought"}),
			schema.NewContentBlock(&schema.AssistantGenText{Text: "hi"}),
		},
	}
	if _, err := c.Generate(testkit.Context(t), llm.Request{
		Messages: []llm.Message{schema.UserAgenticMessage("hello"), prevAssistant, schema.UserAgenticMessage("next")},
	}); err != nil {
		t.Fatal(err)
	}
	if _, hasMax := s.bodies[0]["max_tokens"]; hasMax {
		t.Fatalf("max_tokens should be omitted when unset, got %v", s.bodies[0]["max_tokens"])
	}
	if _, hasEffort := s.bodies[0]["reasoning_effort"]; hasEffort {
		t.Fatalf("reasoning_effort should be omitted when unset, got %v", s.bodies[0]["reasoning_effort"])
	}
	msgs, _ := s.bodies[0]["messages"].([]any)
	if got := msgs[1].(map[string]any)["reasoning_content"]; got != "kept thought" {
		t.Fatalf("expected reasoning_content preserved when PreserveReasoning=true, got %v", got)
	}
}

func TestChatCompletionsRetriesAndErrors(t *testing.T) {
	cfg := llm.Config{
		Model:           "deepseek-v4.1-flash",
		Protocol:        llm.ProtocolChatCompletions,
		BaseURL:         "https://opencode.ai/zen/go/v1",
		APIKey:          "k",
		ReasoningEffort: "high",
	}
	const okBody = `{"id":"c1","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"length","message":{"role":"assistant","content":"partial"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`

	c, _, waiting := chatClient(t, cfg,
		reply{status: 429, body: `{"error":{"type":"rate_limit_exceeded","message":"slow down"}}`, header: http.Header{"Retry-After": {"3"}}},
		reply{status: 200, body: okBody},
	)
	ans, err := c.Generate(testkit.Context(t), hello())
	if err != nil {
		t.Fatal(err)
	}
	if !ans.Cut {
		t.Fatalf("expected Cut=true on finish_reason=length")
	}
	if len(waiting.waits) != 1 || waiting.waits[0] != 3*time.Second {
		t.Fatalf("expected 3s retry wait, got %v", waiting.waits)
	}

	c2, _, _ := chatClient(t, cfg,
		reply{status: 400, body: `{"error":{"code":"context_length_exceeded","message":"maximum context length exceeded"}}`},
	)
	_, err = c2.Generate(testkit.Context(t), hello())
	if !llm.Overflowed(err) {
		t.Fatalf("expected Overflowed error, got %v", err)
	}
}

func TestDirectResponsesBaseURL(t *testing.T) {
	s := &script{replies: []reply{{status: 200, body: answered}}}
	c, err := llm.New(context.Background(), llm.Deps{
		Config: llm.Config{
			Model:           "gpt-6.3-astra",
			Protocol:        llm.ProtocolResponses,
			BaseURL:         "http://127.0.0.1:18899/custom/v1",
			APIKey:          "direct_key",
			SessionHeader:   "X-Session-ID",
			ReasoningEffort: "xhigh",
			MaxOutputTokens: 32768,
		},
		Transport: s,
		Clock:     testkit.Clock(),
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	r := hello()
	r.Effort = "xhigh"
	if _, err := c.Generate(testkit.Context(t), r); err != nil {
		t.Fatal(err)
	}
	if s.urls[0] != "http://127.0.0.1:18899/custom/v1/responses" {
		t.Fatalf("url = %s", s.urls[0])
	}
	if s.headers[0].Get("Authorization") != "Bearer direct_key" || s.headers[0].Get("X-Session-ID") != "SES-1" {
		t.Fatalf("headers = %v", s.headers[0])
	}
	rsn, _ := s.bodies[0]["reasoning"].(map[string]any)
	if rsn["effort"] != "xhigh" {
		t.Fatalf("reasoning = %v", rsn)
	}
	if int(s.bodies[0]["max_output_tokens"].(float64)) != 32768 {
		t.Fatalf("max_output_tokens = %v", s.bodies[0]["max_output_tokens"])
	}
}

func TestChatCompletionsAnthropicCacheControl(t *testing.T) {
	const okBody = `{"id":"c1","model":"anthropic/claude-sonnet-5-6","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1000,"completion_tokens":20,"total_tokens":1020,"prompt_tokens_details":{"cached_tokens":800}}}`
	tools := json.RawMessage(`[
		{"type":"function","name":"search","description":"search web","parameters":{"type":"object","properties":{}}},
		{"type":"function","name":"fetch","description":"fetch page","parameters":{"type":"object","properties":{}}}
	]`)
	req := llm.Request{
		Messages: []llm.Message{
			{Role: schema.AgenticRoleTypeSystem, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.UserInputText{Text: "system rules"})}},
			{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.UserInputText{Text: "older news"})}},
			{Role: schema.AgenticRoleTypeAssistant, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.AssistantGenText{Text: "checking"}), schema.NewContentBlock(&schema.FunctionToolCall{CallID: "c1", Name: "search", Arguments: `{}`})}},
			{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{CallID: "c1", Content: []*schema.FunctionToolResultContentBlock{{Text: &schema.UserInputText{Text: "search hit"}}}})}},
		},
		Tools:    tools,
		CacheKey: "SES-CLAUDE-1",
	}

	c, s, _ := chatClient(t, llm.Config{
		Model:    "anthropic/claude-sonnet-5-6",
		Protocol: llm.ProtocolChatCompletions,
		BaseURL:  "https://openrouter.ai/api/v1",
		APIKey:   "k",
	}, reply{status: 200, body: okBody})
	if _, err := c.Generate(testkit.Context(t), req); err != nil {
		t.Fatal(err)
	}
	msgs := s.bodies[0]["messages"].([]any)
	sysContent, ok := msgs[0].(map[string]any)["content"].([]any)
	if !ok || len(sysContent) != 1 || sysContent[0].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected ephemeral cache_control on system message, got %v", msgs[0])
	}
	if _, isStr := msgs[1].(map[string]any)["content"].(string); !isStr {
		t.Fatalf("expected older user message outside 2-message rolling window to stay plain string, got %T", msgs[1].(map[string]any)["content"])
	}
	asstContent, ok := msgs[2].(map[string]any)["content"].([]any)
	if !ok || len(asstContent) != 1 || asstContent[0].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected ephemeral cache_control on second-to-last message, got %v", msgs[2])
	}
	toolContent, ok := msgs[3].(map[string]any)["content"].([]any)
	if !ok || len(toolContent) != 1 || toolContent[0].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected ephemeral cache_control on latest tool message for openrouter, got %v", msgs[3])
	}
	gotTools := s.bodies[0]["tools"].([]any)
	if _, has := gotTools[0].(map[string]any)["cache_control"]; has {
		t.Fatalf("did not expect cache_control on first tool")
	}
	if gotTools[1].(map[string]any)["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("expected ephemeral cache_control on last tool, got %v", gotTools[1])
	}

	cProxy, sProxy, _ := chatClient(t, llm.Config{
		Model:    "rmr/anthropic/claude-sonnet-5-6",
		Protocol: llm.ProtocolChatCompletions,
		BaseURL:  "https://bifrost.vkusvill.ru/v1",
		APIKey:   "k",
	}, reply{status: 200, body: okBody})
	if _, err := cProxy.Generate(testkit.Context(t), req); err != nil {
		t.Fatal(err)
	}
	pMsgs := sProxy.bodies[0]["messages"].([]any)
	if _, isStr := pMsgs[3].(map[string]any)["content"].(string); !isStr {
		t.Fatalf("expected tool message to stay plain string on non-openrouter gateway, got %T", pMsgs[3].(map[string]any)["content"])
	}
	if _, ok := pMsgs[2].(map[string]any)["content"].([]any); !ok {
		t.Fatalf("expected assistant message to receive rolling breakpoint on non-openrouter gateway")
	}
	if _, ok := pMsgs[1].(map[string]any)["content"].([]any); !ok {
		t.Fatalf("expected user message to receive reallocated rolling breakpoint on non-openrouter gateway")
	}

	cOff, sOff, _ := chatClient(t, llm.Config{
		Model:        "claude-sonnet-5-6",
		Protocol:     llm.ProtocolChatCompletions,
		BaseURL:      "https://api.anthropic.com/v1",
		APIKey:       "k",
		CacheControl: "off",
	}, reply{status: 200, body: okBody})
	if _, err := cOff.Generate(testkit.Context(t), req); err != nil {
		t.Fatal(err)
	}
	offMsgs := sOff.bodies[0]["messages"].([]any)
	if _, isStr := offMsgs[0].(map[string]any)["content"].(string); !isStr {
		t.Fatalf("expected plain string system content when CacheControl=off, got %T", offMsgs[0].(map[string]any)["content"])
	}
	offTools := sOff.bodies[0]["tools"].([]any)
	if _, has := offTools[1].(map[string]any)["cache_control"]; has {
		t.Fatalf("did not expect tool cache_control when CacheControl=off")
	}

	cOther, sOther, _ := chatClient(t, llm.Config{
		Model:    "mistral-5-flash",
		Protocol: llm.ProtocolChatCompletions,
		BaseURL:  "http://127.0.0.1:19005/v1",
		APIKey:   "k",
	}, reply{status: 200, body: okBody})
	if _, err := cOther.Generate(testkit.Context(t), req); err != nil {
		t.Fatal(err)
	}
	otherMsgs := sOther.bodies[0]["messages"].([]any)
	if _, isStr := otherMsgs[0].(map[string]any)["content"].(string); !isStr {
		t.Fatalf("did not expect cache_control on non-Claude model by default")
	}
}
