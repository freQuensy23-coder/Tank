package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/cloudwego/eino/schema"
)

const anthropicVersion = "2023-06-01"

const defaultAnthropicMaxTokens = 16384

const redactedThinkingExtraKey = "anthropic_redacted_thinking"

type anthropicBackend struct {
	client   *http.Client
	endpoint string
	cfg      Config
	callSeq  atomic.Uint64
}

type anthropicRequest struct {
	Model     string              `json:"model"`
	MaxTokens int                 `json:"max_tokens"`
	System    []anthropicBlock    `json:"system,omitempty"`
	Messages  []anthropicMessage  `json:"messages"`
	Tools     []anthropicTool     `json:"tools,omitempty"`
	Thinking  *anthropicThinking  `json:"thinking,omitempty"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicTool struct {
	Name         string            `json:"name"`
	Description  string            `json:"description,omitempty"`
	InputSchema  any               `json:"input_schema"`
	CacheControl *chatCacheControl `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicBlock struct {
	Type         string            `json:"type"`
	Text         string            `json:"text,omitempty"`
	Thinking     string            `json:"thinking,omitempty"`
	Signature    string            `json:"signature,omitempty"`
	Data         string            `json:"data,omitempty"`
	ID           string            `json:"id,omitempty"`
	Name         string            `json:"name,omitempty"`
	Input        json.RawMessage   `json:"input,omitempty"`
	ToolUseID    string            `json:"tool_use_id,omitempty"`
	Content      string            `json:"content,omitempty"`
	CacheControl *chatCacheControl `json:"cache_control,omitempty"`
}

type anthropicResponse struct {
	ID         string               `json:"id"`
	Model      string               `json:"model"`
	StopReason string               `json:"stop_reason"`
	Content    []anthropicRespBlock `json:"content"`
	Usage      *anthropicUsage      `json:"usage"`
}

type anthropicRespBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type anthropicUsage struct {
	InputTokens              int32 `json:"input_tokens"`
	CacheCreationInputTokens int32 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int32 `json:"cache_read_input_tokens"`
	OutputTokens             int32 `json:"output_tokens"`
}

func newAnthropicBackend(cfg Config, transport http.RoundTripper) *anthropicBackend {
	endpoint := strings.TrimRight(cfg.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/messages") {
		if strings.HasSuffix(endpoint, "/v1") {
			endpoint += "/messages"
		} else {
			endpoint += "/v1/messages"
		}
	}
	return &anthropicBackend{
		client:   &http.Client{Transport: transport},
		endpoint: endpoint,
		cfg:      cfg,
	}
}

func (b *anthropicBackend) once(ctx context.Context, r Request) (*Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	tools, err := convertAnthropicTools(r.Tools)
	if err != nil {
		return nil, err
	}
	systemBlocks, messages := convertAnthropicMessages(r.Messages)
	if cacheMode := resolveAnthropicCacheControl(b.cfg.Model, b.cfg.CacheControl); cacheMode != "" {
		applyNativeAnthropicCacheControl(systemBlocks, tools, messages, cacheMode)
	}

	maxTok := b.cfg.MaxOutputTokens
	if maxTok <= 0 {
		maxTok = defaultAnthropicMaxTokens
	}
	effort := strings.TrimSpace(r.Effort)
	if effort == "" {
		effort = b.cfg.ReasoningEffort
	}
	var thinking *anthropicThinking
	if budget := anthropicThinkingBudget(effort); budget > 0 {
		if maxTok <= budget {
			maxTok = budget + 4096
		}
		thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}

	payload := anthropicRequest{
		Model:     b.cfg.Model,
		MaxTokens: maxTok,
		System:    systemBlocks,
		Messages:  messages,
		Tools:     tools,
		Thinking:  thinking,
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", anthropicVersion)
	if b.cfg.APIKey != "" {
		if strings.HasPrefix(b.cfg.APIKey, "sk-ant-oat") {
			req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)
		} else {
			req.Header.Set("x-api-key", b.cfg.APIKey)
		}
	}
	if b.cfg.SessionHeader != "" && strings.TrimSpace(r.CacheKey) != "" {
		req.Header.Set(b.cfg.SessionHeader, strings.TrimSpace(r.CacheKey))
	}
	for k, v := range b.cfg.Headers {
		req.Header.Set(k, v)
	}

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	rawResp, err := readAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseHTTPError(resp.StatusCode, resp.Header, rawResp)
	}

	var parsed anthropicResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return nil, &unfinished{status: "invalid", message: err.Error()}
	}
	if parsed.StopReason == "refusal" {
		return nil, &unfinished{status: "refusal", finish: contentFilter}
	}

	msg := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	for _, blk := range parsed.Content {
		switch blk.Type {
		case "thinking":
			if strings.TrimSpace(blk.Thinking) != "" || blk.Signature != "" {
				msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.Reasoning{
					Text:      blk.Thinking,
					Signature: blk.Signature,
				}))
			}
		case "redacted_thinking":
			if blk.Data != "" {
				cb := schema.NewContentBlock(&schema.Reasoning{Signature: blk.Data})
				cb.Extra = map[string]any{redactedThinkingExtraKey: blk.Data}
				msg.ContentBlocks = append(msg.ContentBlocks, cb)
			}
		case "text":
			if strings.TrimSpace(blk.Text) != "" {
				msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{
					Text: blk.Text,
				}))
			}
		case "tool_use":
			callID := strings.TrimSpace(blk.ID)
			if callID == "" {
				callID = b.nextCallID()
			}
			args := strings.TrimSpace(string(blk.Input))
			if args == "" {
				args = "{}"
			}
			msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.FunctionToolCall{
				CallID:    callID,
				Name:      blk.Name,
				Arguments: args,
			}))
		}
	}

	answer := &Answer{
		Message: msg,
		Cut:     parsed.StopReason == "max_tokens",
	}
	if parsed.Usage != nil {
		inTok := parsed.Usage.InputTokens + parsed.Usage.CacheCreationInputTokens + parsed.Usage.CacheReadInputTokens
		outTok := parsed.Usage.OutputTokens
		answer.TokensIn, answer.TokensOut = &inTok, &outTok
	}
	return answer, nil
}

func convertAnthropicMessages(in []Message) ([]anthropicBlock, []anthropicMessage) {
	var systemBlocks []anthropicBlock
	var messages []anthropicMessage

	appendMsg := func(role string, blocks []anthropicBlock) {
		if len(blocks) == 0 {
			return
		}
		if len(messages) > 0 && messages[len(messages)-1].Role == role {
			messages[len(messages)-1].Content = append(messages[len(messages)-1].Content, blocks...)
			return
		}
		messages = append(messages, anthropicMessage{Role: role, Content: blocks})
	}

	for _, m := range in {
		if m == nil {
			continue
		}
		switch m.Role {
		case schema.AgenticRoleTypeSystem:
			text := collectTextBlocks(m.ContentBlocks)
			if strings.TrimSpace(text) != "" {
				systemBlocks = append(systemBlocks, anthropicBlock{Type: "text", Text: text})
			}
		case schema.AgenticRoleTypeAssistant:
			var blocks []anthropicBlock
			for _, b := range m.ContentBlocks {
				if b == nil {
					continue
				}
				if b.Extra != nil {
					if data, ok := b.Extra[redactedThinkingExtraKey].(string); ok && data != "" {
						blocks = append(blocks, anthropicBlock{Type: "redacted_thinking", Data: data})
						continue
					}
				}
				if b.Reasoning != nil && b.Reasoning.Signature != "" {
					blocks = append(blocks, anthropicBlock{
						Type:      "thinking",
						Thinking:  b.Reasoning.Text,
						Signature: b.Reasoning.Signature,
					})
				}
				if b.AssistantGenText != nil && strings.TrimSpace(b.AssistantGenText.Text) != "" {
					blocks = append(blocks, anthropicBlock{Type: "text", Text: b.AssistantGenText.Text})
				}
				if b.FunctionToolCall != nil {
					rawArgs := strings.TrimSpace(b.FunctionToolCall.Arguments)
					if rawArgs == "" || !json.Valid([]byte(rawArgs)) {
						rawArgs = "{}"
					}
					blocks = append(blocks, anthropicBlock{
						Type:  "tool_use",
						ID:    b.FunctionToolCall.CallID,
						Name:  b.FunctionToolCall.Name,
						Input: json.RawMessage(rawArgs),
					})
				}
			}
			appendMsg("assistant", blocks)
		default:
			var blocks []anthropicBlock
			for _, b := range m.ContentBlocks {
				if b == nil {
					continue
				}
				if b.FunctionToolResult != nil {
					blocks = append(blocks, anthropicBlock{
						Type:      "tool_result",
						ToolUseID: b.FunctionToolResult.CallID,
						Content:   flattenToolResult(b.FunctionToolResult),
					})
					continue
				}
				if b.UserInputText != nil && strings.TrimSpace(b.UserInputText.Text) != "" {
					blocks = append(blocks, anthropicBlock{Type: "text", Text: b.UserInputText.Text})
				}
			}
			appendMsg("user", blocks)
		}
	}
	return systemBlocks, messages
}

func convertAnthropicTools(raw json.RawMessage) ([]anthropicTool, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]anthropicTool, 0, len(items))
	for _, item := range items {
		if item["type"] != "function" {
			continue
		}
		var name, desc string
		var params any
		if fn, ok := item["function"].(map[string]any); ok {
			name, _ = fn["name"].(string)
			desc, _ = fn["description"].(string)
			params = stripStrictFormats(fn["parameters"])
		} else {
			name, _ = item["name"].(string)
			desc, _ = item["description"].(string)
			params = stripStrictFormats(item["parameters"])
		}
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, anthropicTool{
			Name:        name,
			Description: desc,
			InputSchema: params,
		})
	}
	return out, nil
}

func applyNativeAnthropicCacheControl(systemBlocks []anthropicBlock, tools []anthropicTool, messages []anthropicMessage, mode string) {
	cc := &chatCacheControl{Type: mode}
	used := 0
	if len(systemBlocks) > 0 {
		systemBlocks[len(systemBlocks)-1].CacheControl = cc
		used++
	}
	if len(tools) > 0 {
		tools[len(tools)-1].CacheControl = cc
		used++
	}
	remaining := 4 - used
	if remaining <= 0 || len(messages) == 0 {
		return
	}
	marked := 0
	for i := len(messages) - 1; i >= 0 && marked < remaining; i-- {
		blocks := messages[i].Content
		for j := len(blocks) - 1; j >= 0; j-- {
			if blocks[j].Type == "thinking" || blocks[j].Type == "redacted_thinking" {
				continue
			}
			blocks[j].CacheControl = cc
			marked++
			break
		}
	}
}

func anthropicThinkingBudget(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return 1024
	case "medium":
		return 4096
	case "high":
		return 8192
	case "xhigh", "max":
		return 16384
	default:
		return 0
	}
}

func (b *anthropicBackend) nextCallID() string {
	return fmt.Sprintf("toolu_%08x", b.callSeq.Add(1))
}
