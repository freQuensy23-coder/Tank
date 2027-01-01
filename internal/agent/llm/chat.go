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

type httpError struct {
	status  int
	code    string
	message string
	header  http.Header
}

func (e *httpError) Error() string {
	if e.message != "" {
		return e.message
	}
	return http.StatusText(e.status)
}

type chatBackend struct {
	client   *http.Client
	endpoint string
	cfg      Config
	callSeq  atomic.Uint64
}

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Tools           []chatTool    `json:"tools,omitempty"`
	ToolChoice      string        `json:"tool_choice,omitempty"`
	Stream          bool          `json:"stream"`
	MaxTokens       int           `json:"max_tokens,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
}

type chatMessage struct {
	Role             string         `json:"role"`
	Content          any            `json:"content,omitempty"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolFunction `json:"function"`
}

type chatToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatCacheControl struct {
	Type string `json:"type"`
}

type chatContentPart struct {
	Type         string            `json:"type"`
	Text         string            `json:"text"`
	CacheControl *chatCacheControl `json:"cache_control,omitempty"`
}

type chatTool struct {
	Type         string            `json:"type"`
	Function     chatToolDefBody   `json:"function"`
	CacheControl *chatCacheControl `json:"cache_control,omitempty"`
}

type chatToolDefBody struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type chatResponse struct {
	ID      string       `json:"id"`
	Model   string       `json:"model"`
	Choices []chatChoice `json:"choices"`
	Usage   *chatUsage   `json:"usage"`
}

type chatChoice struct {
	Index        int             `json:"index"`
	Message      chatRespMessage `json:"message"`
	FinishReason string          `json:"finish_reason"`
}

type chatRespMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content"`
	Reasoning        string         `json:"reasoning"`
	ToolCalls        []chatToolCall `json:"tool_calls"`
}

type chatPromptTokensDetails struct {
	CachedTokens int32 `json:"cached_tokens"`
}

type chatUsage struct {
	PromptTokens             int32                    `json:"prompt_tokens"`
	CompletionTokens         int32                    `json:"completion_tokens"`
	TotalTokens              int32                    `json:"total_tokens"`
	PromptTokensDetails      *chatPromptTokensDetails `json:"prompt_tokens_details,omitempty"`
	CacheReadInputTokens     int32                    `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int32                    `json:"cache_creation_input_tokens,omitempty"`
}

func newChatBackend(cfg Config, transport http.RoundTripper) *chatBackend {
	endpoint := strings.TrimRight(cfg.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	return &chatBackend{
		client:   &http.Client{Transport: transport},
		endpoint: endpoint,
		cfg:      cfg,
	}
}

func (b *chatBackend) once(ctx context.Context, r Request) (*Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	effort := strings.TrimSpace(r.Effort)
	if effort == "" {
		effort = b.cfg.ReasoningEffort
	}
	tools, err := convertChatTools(r.Tools)
	if err != nil {
		return nil, err
	}
	messages := convertChatMessages(r.Messages, b.cfg.PreserveReasoning)
	if cacheMode := resolveAnthropicCacheControl(b.cfg.Model, b.cfg.CacheControl); cacheMode != "" {
		applyAnthropicCacheControl(messages, tools, cacheMode, toolPartMarkersSupported(b.cfg.BaseURL))
	}
	payload := chatRequest{
		Model:           b.cfg.Model,
		Messages:        messages,
		Stream:          false,
		MaxTokens:       b.cfg.MaxOutputTokens,
		ReasoningEffort: effort,
	}
	if len(tools) > 0 {
		payload.Tools = tools
		payload.ToolChoice = "auto"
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
	if b.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)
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

	var parsed chatResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return nil, &unfinished{status: "invalid", message: err.Error()}
	}
	if len(parsed.Choices) == 0 {
		return nil, &unfinished{status: "invalid", message: "no choices in chat completion response"}
	}
	choice := parsed.Choices[0]
	if choice.FinishReason == "content_filter" {
		return nil, &unfinished{status: "content_filter", finish: contentFilter}
	}

	msg := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	reasoningText := choice.Message.ReasoningContent
	if reasoningText == "" {
		reasoningText = choice.Message.Reasoning
	}
	if strings.TrimSpace(reasoningText) != "" {
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.Reasoning{
			Text: reasoningText,
		}))
	}
	if strings.TrimSpace(choice.Message.Content) != "" {
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{
			Text: choice.Message.Content,
		}))
	}
	for _, tc := range choice.Message.ToolCalls {
		callID := strings.TrimSpace(tc.ID)
		if callID == "" {
			callID = b.nextCallID()
		}
		args := strings.TrimSpace(tc.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.FunctionToolCall{
			CallID:    callID,
			Name:      tc.Function.Name,
			Arguments: args,
		}))
	}

	answer := &Answer{
		Message: msg,
		Cut:     choice.FinishReason == "length",
	}
	if parsed.Usage != nil {
		inTok, outTok := parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens
		answer.TokensIn, answer.TokensOut = &inTok, &outTok
	}
	return answer, nil
}

func convertChatMessages(in []Message, preserveReasoning bool) []chatMessage {
	out := make([]chatMessage, 0, len(in))
	for _, m := range in {
		if m == nil {
			continue
		}
		switch m.Role {
		case schema.AgenticRoleTypeSystem:
			text := collectTextBlocks(m.ContentBlocks)
			if text != "" {
				out = append(out, chatMessage{Role: "system", Content: text})
			}
		case schema.AgenticRoleTypeAssistant:
			var textParts, reasonParts []string
			var calls []chatToolCall
			for _, b := range m.ContentBlocks {
				if b == nil {
					continue
				}
				if b.Reasoning != nil && b.Reasoning.Text != "" {
					reasonParts = append(reasonParts, b.Reasoning.Text)
				}
				if b.AssistantGenText != nil && b.AssistantGenText.Text != "" {
					textParts = append(textParts, b.AssistantGenText.Text)
				}
				if b.FunctionToolCall != nil {
					args := strings.TrimSpace(b.FunctionToolCall.Arguments)
					if args == "" {
						args = "{}"
					}
					calls = append(calls, chatToolCall{
						ID:   b.FunctionToolCall.CallID,
						Type: "function",
						Function: chatToolFunction{
							Name:      b.FunctionToolCall.Name,
							Arguments: args,
						},
					})
				}
			}
			cm := chatMessage{Role: "assistant", ToolCalls: calls}
			if len(textParts) > 0 {
				cm.Content = strings.Join(textParts, "\n")
			}
			if preserveReasoning && len(reasonParts) > 0 {
				cm.ReasoningContent = strings.Join(reasonParts, "\n")
			}
			if cm.Content != nil || len(cm.ToolCalls) > 0 {
				out = append(out, cm)
			}
		default:
			var userParts []string
			for _, b := range m.ContentBlocks {
				if b == nil {
					continue
				}
				if b.FunctionToolResult != nil {
					if len(userParts) > 0 {
						out = append(out, chatMessage{Role: "user", Content: strings.Join(userParts, "\n")})
						userParts = nil
					}
					out = append(out, chatMessage{
						Role:       "tool",
						ToolCallID: b.FunctionToolResult.CallID,
						Content:    flattenToolResult(b.FunctionToolResult),
					})
					continue
				}
				if b.UserInputText != nil && b.UserInputText.Text != "" {
					userParts = append(userParts, b.UserInputText.Text)
				}
			}
			if len(userParts) > 0 {
				out = append(out, chatMessage{Role: "user", Content: strings.Join(userParts, "\n")})
			}
		}
	}
	return out
}

func collectTextBlocks(blocks []*schema.ContentBlock) string {
	var parts []string
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if b.UserInputText != nil && b.UserInputText.Text != "" {
			parts = append(parts, b.UserInputText.Text)
		}
		if b.AssistantGenText != nil && b.AssistantGenText.Text != "" {
			parts = append(parts, b.AssistantGenText.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func flattenToolResult(res *schema.FunctionToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if c == nil {
			continue
		}
		if c.Text != nil && c.Text.Text != "" {
			parts = append(parts, c.Text.Text)
		} else if c.Image != nil {
			parts = append(parts, "[image omitted]")
		} else if c.File != nil {
			parts = append(parts, "[file "+c.File.Name+" omitted]")
		}
	}
	return strings.Join(parts, "\n")
}

func convertChatTools(raw json.RawMessage) ([]chatTool, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]chatTool, 0, len(items))
	for _, item := range items {
		if item["type"] != "function" {
			continue
		}
		if fn, ok := item["function"].(map[string]any); ok {
			name, _ := fn["name"].(string)
			desc, _ := fn["description"].(string)
			out = append(out, chatTool{
				Type: "function",
				Function: chatToolDefBody{
					Name:        name,
					Description: desc,
					Parameters:  stripStrictFormats(fn["parameters"]),
				},
			})
			continue
		}
		name, _ := item["name"].(string)
		desc, _ := item["description"].(string)
		params := stripStrictFormats(item["parameters"])
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, chatTool{
			Type: "function",
			Function: chatToolDefBody{
				Name:        name,
				Description: desc,
				Parameters:  params,
			},
		})
	}
	return out, nil
}

func stripStrictFormats(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "format" {
				if s, ok := val.(string); ok && (s == "uri" || s == "date-time") {
					continue
				}
			}
			out[k] = stripStrictFormats(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = stripStrictFormats(val)
		}
		return out
	default:
		return v
	}
}

func parseHTTPError(status int, header http.Header, body []byte) *httpError {
	he := &httpError{status: status, header: header}
	var envelope struct {
		Error struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && (envelope.Error.Message != "" || envelope.Error.Type != "" || envelope.Error.Code != nil) {
		he.message = envelope.Error.Message
		if s, ok := envelope.Error.Code.(string); ok && s != "" {
			he.code = s
		} else if envelope.Error.Type != "" {
			he.code = envelope.Error.Type
		}
		return he
	}
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > 240 {
		trimmed = trimmed[:240]
	}
	he.message = trimmed
	return he
}

func (b *chatBackend) nextCallID() string {
	return fmt.Sprintf("c%08x", b.callSeq.Add(1))
}

func resolveAnthropicCacheControl(model, configured string) string {
	switch strings.ToLower(strings.TrimSpace(configured)) {
	case "off", "none":
		return ""
	case "ephemeral":
		return "ephemeral"
	case "", "auto":
		lower := strings.ToLower(strings.TrimSpace(model))
		if strings.Contains(lower, "claude") || strings.Contains(lower, "anthropic") {
			return "ephemeral"
		}
		return ""
	default:
		return ""
	}
}

func toolPartMarkersSupported(baseURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(baseURL))
	return strings.Contains(lower, "openrouter.ai") || strings.Contains(lower, "nousresearch.com")
}

func applyAnthropicCacheControl(messages []chatMessage, tools []chatTool, mode string, toolPartMarkers bool) {
	cc := &chatCacheControl{Type: mode}

	markTextMessage := func(m *chatMessage) bool {
		text, ok := m.Content.(string)
		if !ok || strings.TrimSpace(text) == "" {
			return false
		}
		m.Content = []chatContentPart{{
			Type:         "text",
			Text:         text,
			CacheControl: cc,
		}}
		return true
	}

	used := 0
	lastSystem := -1
	for i := range messages {
		if messages[i].Role == "system" {
			lastSystem = i
		}
	}
	if lastSystem >= 0 && markTextMessage(&messages[lastSystem]) {
		used++
	}

	if len(tools) > 0 {
		tools[len(tools)-1].CacheControl = cc
		used++
	}

	remaining := 4 - used
	if remaining <= 0 {
		return
	}
	marked := 0
	for i := len(messages) - 1; i >= 0 && marked < remaining; i-- {
		role := messages[i].Role
		if role == "system" {
			continue
		}
		if role == "tool" && !toolPartMarkers {
			continue
		}
		if markTextMessage(&messages[i]) {
			marked++
		}
	}
}
