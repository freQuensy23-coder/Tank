package llm_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func chatClient(t *testing.T, agentYAML string, apiKey string, replies ...reply) (*llm.Client, *script, *patient) {
	t.Helper()
	s, waiting := &script{replies: replies}, &patient{Fake: testkit.Clock()}
	base := testkit.Generation(t)
	gen, err := base.WithOverrides(base.Settings(), map[string][]byte{"agent.yaml": []byte(agentYAML)})
	if err != nil {
		t.Fatal(err)
	}
	c, err := llm.New(context.Background(), llm.Deps{
		Gen:       gen,
		Transport: s,
		APIKey:    apiKey,
		Clock:     waiting,
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, s, waiting
}

func TestChatCompletionsMultiTurnAndEffort(t *testing.T) {
	const cfg = `prompt_version: baseline-5.0-one-decision
model_id: mistral-5-flash
protocol: chat_completions
base_url: http://127.0.0.1:19005/v1
session_header: X-Session-ID
headers:
  X-Custom: tank-test
reasoning_effort: low
research_reasoning_effort: max
max_output_tokens: 4096
`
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

	c, s, _ := chatClient(t, cfg, "tok_secret_123", reply{status: 200, body: replyBody})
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
	if int(body["max_tokens"].(float64)) != 4096 {
		t.Fatalf("max_tokens = %v", body["max_tokens"])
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

func TestChatCompletionsRetriesAndErrors(t *testing.T) {
	const cfg = `prompt_version: baseline-5.0-one-decision
model_id: deepseek-v4.1-flash
protocol: chat_completions
base_url: https://opencode.ai/zen/go/v1
reasoning_effort: high
`
	const okBody = `{"id":"c1","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"length","message":{"role":"assistant","content":"partial"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`

	c, _, waiting := chatClient(t, cfg, "k",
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

	c2, _, _ := chatClient(t, cfg, "k",
		reply{status: 400, body: `{"error":{"code":"context_length_exceeded","message":"maximum context length exceeded"}}`},
	)
	_, err = c2.Generate(testkit.Context(t), hello())
	if !llm.Overflowed(err) {
		t.Fatalf("expected Overflowed error, got %v", err)
	}
}

func TestDirectResponsesBaseURL(t *testing.T) {
	const cfg = `prompt_version: baseline-5.0-one-decision
model_id: gpt-6.3-astra
protocol: responses
base_url: http://127.0.0.1:18899/custom/v1
session_header: X-Session-ID
reasoning_effort: xhigh
`
	s := &script{replies: []reply{{status: 200, body: answered}}}
	base := testkit.Generation(t)
	gen, err := base.WithOverrides(base.Settings(), map[string][]byte{"agent.yaml": []byte(cfg)})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := gen.Agent()
	if err != nil || ag.Protocol != config.ProtocolResponses || ag.UsesCodexGateway() {
		t.Fatalf("unexpected agent settings: %+v, err=%v", ag, err)
	}
	c, err := llm.New(context.Background(), llm.Deps{
		Gen:       gen,
		Transport: s,
		APIKey:    "direct_key",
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
	_ = io.Discard
}
