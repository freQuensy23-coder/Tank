package llm

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/schema"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	ProtocolResponses       = "responses"
	ProtocolChatCompletions = "chat_completions"
	ProtocolAnthropic       = "anthropic"

	address = "http://codex.internal/v1"

	attempts       = 3
	firstPause     = 2 * time.Second
	longestPause   = 30 * time.Second
	longestOutage  = time.Minute
	requestTimeout = 15 * time.Minute
)

type Message = *schema.AgenticMessage

type Config struct {
	Model             string
	Protocol          string
	BaseURL           string
	APIKey            string
	ReasoningEffort   string
	SessionHeader     string
	Headers           map[string]string
	MaxOutputTokens   int
	PreserveReasoning bool
	CacheControl      string
	Replay            bool
}

func (c Config) UsesCodexGateway() bool {
	return strings.TrimSpace(c.Protocol) != ProtocolChatCompletions &&
		strings.TrimSpace(c.Protocol) != ProtocolAnthropic &&
		strings.TrimSpace(c.BaseURL) == ""
}

func (c Config) normalized() (Config, error) {
	out := c
	out.Model = strings.TrimSpace(c.Model)
	if out.Model == "" {
		return Config{}, fault.Config("LLM model is required")
	}
	out.Protocol = strings.TrimSpace(c.Protocol)
	if out.Protocol == "" {
		out.Protocol = ProtocolResponses
	}
	if out.Protocol != ProtocolResponses && out.Protocol != ProtocolChatCompletions && out.Protocol != ProtocolAnthropic {
		return Config{}, fault.Config("LLM protocol must be %s, %s, or %s", ProtocolResponses, ProtocolChatCompletions, ProtocolAnthropic)
	}
	out.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if (out.Protocol == ProtocolChatCompletions || out.Protocol == ProtocolAnthropic) && out.BaseURL == "" {
		return Config{}, fault.Config("LLM base_url is required when protocol is %s", out.Protocol)
	}
	out.APIKey = strings.TrimSpace(c.APIKey)
	out.ReasoningEffort = strings.TrimSpace(c.ReasoningEffort)
	out.SessionHeader = strings.TrimSpace(c.SessionHeader)
	out.CacheControl = strings.ToLower(strings.TrimSpace(c.CacheControl))
	switch out.CacheControl {
	case "", "auto", "ephemeral", "off", "none":
	default:
		return Config{}, fault.Config("LLM cache_control must be auto, ephemeral, or off")
	}
	if out.MaxOutputTokens < 0 {
		return Config{}, fault.Config("LLM max_output_tokens must not be negative")
	}
	if len(c.Headers) > 0 {
		out.Headers = maps.Clone(c.Headers)
	}
	return out, nil
}

type Deps struct {
	Config    Config
	Transport http.RoundTripper
	Clock     clock.Clock
	Log       *slog.Logger
}

type Client struct {
	model     *agenticopenai.ResponsesModel
	chat      *chatBackend
	anthropic *anthropicBackend
	clock     clock.Clock
	log       *slog.Logger

	replay bool
}

type Request struct {
	Messages []Message
	Tools    json.RawMessage
	CacheKey string
	Effort   string
}

type Answer struct {
	Message             Message
	TokensIn, TokensOut *int32
	Cut                 bool
}

type sessionHeaderKey struct{}

type headerTransport struct {
	next          http.RoundTripper
	apiKey        string
	sessionHeader string
	headers       map[string]string
}

func (h *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if h.apiKey != "" && clone.Header.Get("Authorization") == "" {
		clone.Header.Set("Authorization", "Bearer "+h.apiKey)
	}
	if h.sessionHeader != "" {
		if key, _ := req.Context().Value(sessionHeaderKey{}).(string); key != "" {
			clone.Header.Set(h.sessionHeader, key)
		}
	}
	for k, v := range h.headers {
		clone.Header.Set(k, v)
	}
	return h.next.RoundTrip(clone)
}

func New(ctx context.Context, d Deps) (*Client, error) {
	cfg, err := d.Config.normalized()
	if err != nil {
		return nil, err
	}
	rt := d.Transport
	if rt == nil {
		if cfg.UsesCodexGateway() {
			return nil, fault.Config("The model client needs a transport")
		}
		rt = http.DefaultTransport
	}
	clk := d.Clock
	if clk == nil {
		clk = clock.System{}
	}
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if cfg.Protocol == ProtocolChatCompletions {
		return &Client{
			chat:   newChatBackend(cfg, rt),
			clock:  clk,
			log:    log,
			replay: cfg.Replay,
		}, nil
	}
	if cfg.Protocol == ProtocolAnthropic {
		return &Client{
			anthropic: newAnthropicBackend(cfg, rt),
			clock:     clk,
			log:       log,
			replay:    cfg.Replay,
		}, nil
	}
	baseURL := address
	if cfg.BaseURL != "" {
		baseURL = cfg.BaseURL
		if cfg.APIKey != "" || cfg.SessionHeader != "" || len(cfg.Headers) > 0 {
			rt = &headerTransport{
				next:          rt,
				apiKey:        cfg.APIKey,
				sessionHeader: cfg.SessionHeader,
				headers:       cfg.Headers,
			}
		}
	}
	store, parallel, retries := false, true, 0
	rc := &agenticopenai.ResponsesConfig{
		BaseURL:           baseURL,
		HTTPClient:        &http.Client{Transport: &transport{next: rt}},
		MaxRetries:        &retries,
		Model:             cfg.Model,
		Store:             &store,
		ParallelToolCalls: &parallel,
		Include:           []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent},
	}
	if cfg.MaxOutputTokens > 0 {
		maxTok := cfg.MaxOutputTokens
		rc.MaxTokens = &maxTok
	}
	if cfg.ReasoningEffort != "" {
		rc.Reasoning = reasoning(cfg.ReasoningEffort)
	}
	model, err := agenticopenai.NewResponsesModel(ctx, rc)
	if err != nil {
		return nil, err
	}
	return &Client{model: model, clock: clk, log: log, replay: cfg.Replay}, nil
}

func reasoning(effort string) *responses.ReasoningParam {
	return &responses.ReasoningParam{Effort: shared.ReasoningEffort(effort), Summary: shared.ReasoningSummaryAuto}
}

func (c *Client) Generate(ctx context.Context, r Request) (*Answer, error) {
	began := c.clock.Mono()
	for attempt := 1; ; attempt++ {
		answer, err := c.once(ctx, r)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			return answer, nil
		}
		p := diagnose(err, c.clock.Now())
		c.log.Warn("Model request failed", "class", p.class, "status", p.status, "attempt", attempt)
		pause := max(min(firstPause<<(attempt-1), longestPause), p.retryAfter)
		lost := c.clock.Mono() - began
		if !p.transient || attempt == attempts || pause > longestPause || !c.replay && p.unavailable && lost >= longestOutage {
			return nil, p.failure(lost)
		}
		if err := c.clock.Sleep(ctx, pause); err != nil {
			return nil, err
		}
	}
}

func (c *Client) once(ctx context.Context, r Request) (*Answer, error) {
	if c.chat != nil {
		return c.chat.once(ctx, r)
	}
	if c.anthropic != nil {
		return c.anthropic.once(ctx, r)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	x := newExchange(r.Messages)
	options := []option{agenticopenai.WithResponsesPromptCacheKey(r.CacheKey)}
	if len(r.Tools) > 0 {
		options = append(options, agenticopenai.WithExtraFields(map[string]any{"tools": r.Tools}))
	}
	if r.Effort != "" {
		options = append(options, agenticopenai.WithResponsesReasoning(reasoning(r.Effort)))
	}
	callCtx := context.WithValue(ctx, exchangeKey{}, x)
	if r.CacheKey != "" {
		callCtx = context.WithValue(callCtx, sessionHeaderKey{}, r.CacheKey)
	}
	message, err := c.model.Generate(callCtx, r.Messages, options...)
	if err != nil {
		return nil, err
	}
	cut, err := finished(message)
	if err != nil {
		return nil, err
	}
	x.remember(message)
	answer := &Answer{Message: message, Cut: cut}
	if x.usage != nil {
		answer.TokensIn, answer.TokensOut = &x.usage.InputTokens, &x.usage.OutputTokens
	} else {
		message.ResponseMeta.TokenUsage = nil
	}
	return answer, nil
}
