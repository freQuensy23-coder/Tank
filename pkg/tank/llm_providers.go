package tank

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"sync"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type ChatLLMConfig struct {
	Model             string
	BaseURL           string
	APIKey            string
	ReasoningEffort   string
	ResearchEffort    string
	SessionHeader     string
	Headers           map[string]string
	MaxOutputTokens   int
	PreserveReasoning bool
	Transport         http.RoundTripper
	Clock             Clock
}

type ResponsesLLMConfig struct {
	Model           string
	BaseURL         string
	APIKey          string
	ReasoningEffort string
	ResearchEffort  string
	SessionHeader   string
	Headers         map[string]string
	MaxOutputTokens int
	Transport       http.RoundTripper
	Clock           Clock
}

type CodexLLMConfig struct {
	Model           string
	ReasoningEffort string
	ResearchEffort  string
	MaxOutputTokens int
}

type configuredLLM struct {
	agent     config.AgentSettings
	transport http.RoundTripper
	clock     Clock

	once    sync.Once
	client  *llm.Client
	initErr error
}

func NewChatLLM(cfg ChatLLMConfig) (LLM, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fault.Config("ChatLLMConfig.Model is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, fault.Config("ChatLLMConfig.BaseURL is required")
	}
	if cfg.MaxOutputTokens < 0 {
		return nil, fault.Config("ChatLLMConfig.MaxOutputTokens must not be negative")
	}
	effort := strings.TrimSpace(cfg.ReasoningEffort)
	research := strings.TrimSpace(cfg.ResearchEffort)
	if research == "" {
		research = effort
	}
	return &configuredLLM{
		agent: config.AgentSettings{
			ModelID:           model,
			Protocol:          config.ProtocolChatCompletions,
			BaseURL:           baseURL,
			APIKey:            strings.TrimSpace(cfg.APIKey),
			ReasoningEffort:   effort,
			ResearchEffort:    research,
			SessionHeader:     strings.TrimSpace(cfg.SessionHeader),
			Headers:           maps.Clone(cfg.Headers),
			MaxOutputTokens:   cfg.MaxOutputTokens,
			PreserveReasoning: cfg.PreserveReasoning,
			MaxRunning:        config.DefaultMaxRunning,
			CompactionTokens:  config.DefaultCompactionTokens,
		},
		transport: cfg.Transport,
		clock:     cfg.Clock,
	}, nil
}

func NewResponsesLLM(cfg ResponsesLLMConfig) (LLM, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fault.Config("ResponsesLLMConfig.Model is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, fault.Config("ResponsesLLMConfig.BaseURL is required")
	}
	if cfg.MaxOutputTokens < 0 {
		return nil, fault.Config("ResponsesLLMConfig.MaxOutputTokens must not be negative")
	}
	effort := strings.TrimSpace(cfg.ReasoningEffort)
	research := strings.TrimSpace(cfg.ResearchEffort)
	if research == "" {
		research = effort
	}
	return &configuredLLM{
		agent: config.AgentSettings{
			ModelID:          model,
			Protocol:         config.ProtocolResponses,
			BaseURL:          baseURL,
			APIKey:           strings.TrimSpace(cfg.APIKey),
			ReasoningEffort:  effort,
			ResearchEffort:   research,
			SessionHeader:    strings.TrimSpace(cfg.SessionHeader),
			Headers:          maps.Clone(cfg.Headers),
			MaxOutputTokens:  cfg.MaxOutputTokens,
			MaxRunning:       config.DefaultMaxRunning,
			CompactionTokens: config.DefaultCompactionTokens,
		},
		transport: cfg.Transport,
		clock:     cfg.Clock,
	}, nil
}

func NewCodexLLM(cfg CodexLLMConfig) (LLM, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fault.Config("CodexLLMConfig.Model is required")
	}
	if cfg.MaxOutputTokens < 0 {
		return nil, fault.Config("CodexLLMConfig.MaxOutputTokens must not be negative")
	}
	effort := strings.TrimSpace(cfg.ReasoningEffort)
	research := strings.TrimSpace(cfg.ResearchEffort)
	if research == "" {
		research = effort
	}
	return &configuredLLM{
		agent: config.AgentSettings{
			ModelID:          model,
			Protocol:         config.ProtocolResponses,
			ReasoningEffort:  effort,
			ResearchEffort:   research,
			MaxOutputTokens:  cfg.MaxOutputTokens,
			MaxRunning:       config.DefaultMaxRunning,
			CompactionTokens: config.DefaultCompactionTokens,
		},
	}, nil
}

func (c *configuredLLM) Generate(ctx context.Context, req TurnRequest) (TurnResponse, error) {
	if c.agent.UsesCodexGateway() {
		return TurnResponse{}, fault.Config("CodexLLM requires running inside tank.Engine")
	}
	c.once.Do(func() {
		c.client, c.initErr = llm.New(context.Background(), llm.Deps{
			Config: llm.Config{
				Model:             c.agent.ModelID,
				Protocol:          c.agent.Protocol,
				BaseURL:           c.agent.BaseURL,
				APIKey:            c.agent.APIKey,
				ReasoningEffort:   c.agent.ReasoningEffort,
				SessionHeader:     c.agent.SessionHeader,
				Headers:           c.agent.Headers,
				MaxOutputTokens:   c.agent.MaxOutputTokens,
				PreserveReasoning: c.agent.PreserveReasoning,
			},
			Transport: c.transport,
			Clock:     c.clock,
		})
	})
	if c.initErr != nil {
		return TurnResponse{}, c.initErr
	}
	client := c.client
	msgs := make([]llm.Message, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, schema.SystemAgenticMessage(req.System))
	}
	for _, m := range req.Messages {
		msgs = append(msgs, fromPublicMessage(m))
	}
	ans, err := client.Generate(ctx, llm.Request{
		Messages: msgs,
		Tools:    req.ToolsJSON,
		Effort:   req.Effort,
	})
	if err != nil {
		return TurnResponse{}, err
	}
	out := TurnResponse{}
	if ans.TokensIn != nil {
		out.TokensIn = *ans.TokensIn
	}
	if ans.TokensOut != nil {
		out.TokensOut = *ans.TokensOut
	}
	if ans.Message != nil {
		var texts []string
		for _, b := range ans.Message.ContentBlocks {
			if b == nil {
				continue
			}
			if b.AssistantGenText != nil && b.AssistantGenText.Text != "" {
				texts = append(texts, b.AssistantGenText.Text)
			}
			if b.FunctionToolCall != nil {
				out.ToolCalls = append(out.ToolCalls, ToolCallRequest{
					ID:        b.FunctionToolCall.CallID,
					Name:      b.FunctionToolCall.Name,
					Arguments: b.FunctionToolCall.Arguments,
				})
			}
		}
		out.Text = strings.Join(texts, "\n")
	}
	return out, nil
}

func fromPublicMessage(m Message) llm.Message {
	role := schema.AgenticRoleTypeUser
	switch strings.ToLower(m.Role) {
	case "assistant":
		role = schema.AgenticRoleTypeAssistant
	case "system":
		role = schema.AgenticRoleTypeSystem
	}
	blocks := make([]*schema.ContentBlock, 0, 1+len(m.ToolCalls)+len(m.ToolResults))
	if m.Text != "" {
		if role == schema.AgenticRoleTypeAssistant {
			blocks = append(blocks, &schema.ContentBlock{
				Type:             schema.ContentBlockTypeAssistantGenText,
				AssistantGenText: &schema.AssistantGenText{Text: m.Text},
			})
		} else {
			blocks = append(blocks, &schema.ContentBlock{
				Type:          schema.ContentBlockTypeUserInputText,
				UserInputText: &schema.UserInputText{Text: m.Text},
			})
		}
	}
	for _, tc := range m.ToolCalls {
		blocks = append(blocks, &schema.ContentBlock{
			Type: schema.ContentBlockTypeFunctionToolCall,
			FunctionToolCall: &schema.FunctionToolCall{
				CallID:    tc.ID,
				Name:      tc.Name,
				Arguments: tc.Arguments,
			},
		})
	}
	for _, tr := range m.ToolResults {
		blocks = append(blocks, &schema.ContentBlock{
			Type: schema.ContentBlockTypeFunctionToolResult,
			FunctionToolResult: &schema.FunctionToolResult{
				CallID: tr.CallID,
				Name:   tr.Name,
				Content: []*schema.FunctionToolResultContentBlock{{
					Type: schema.FunctionToolResultContentBlockTypeText,
					Text: &schema.UserInputText{Text: tr.Output},
				}},
			},
		})
	}
	return &schema.AgenticMessage{Role: role, ContentBlocks: blocks}
}
