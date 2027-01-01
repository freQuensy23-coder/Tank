package llm

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/schema"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	address = "http://codex.internal/v1"

	attempts       = 3
	firstPause     = 2 * time.Second
	longestPause   = 30 * time.Second
	longestOutage  = time.Minute
	requestTimeout = 15 * time.Minute
)

type Message = *schema.AgenticMessage

type Deps struct {
	Gen       *config.Generation
	Transport http.RoundTripper
	APIKey    string
	Clock     clock.Clock
	Log       *slog.Logger
}

type Client struct {
	model *agenticopenai.ResponsesModel
	chat  *chatBackend
	clock clock.Clock
	log   *slog.Logger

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
	settings, err := d.Gen.Agent()
	if err != nil {
		return nil, err
	}
	rt := d.Transport
	if rt == nil {
		if settings.UsesCodexGateway() {
			return nil, fault.Config("The model client needs a transport")
		}
		rt = http.DefaultTransport
	}
	apiKey := strings.TrimSpace(d.APIKey)
	if apiKey == "" {
		apiKey, err = settings.ResolveAPIKey(nil)
		if err != nil {
			return nil, err
		}
	}
	if settings.Protocol == config.ProtocolChatCompletions {
		return &Client{
			chat:   newChatBackend(settings, rt, apiKey),
			clock:  d.Clock,
			log:    d.Log,
			replay: d.Gen.Settings().Replay,
		}, nil
	}
	baseURL := address
	if settings.BaseURL != "" {
		baseURL = settings.BaseURL
		if apiKey != "" || settings.SessionHeader != "" || len(settings.Headers) > 0 {
			rt = &headerTransport{
				next:          rt,
				apiKey:        apiKey,
				sessionHeader: settings.SessionHeader,
				headers:       settings.Headers,
			}
		}
	}
	store, parallel, retries := false, true, 0
	cfg := &agenticopenai.ResponsesConfig{
		BaseURL:           baseURL,
		HTTPClient:        &http.Client{Transport: &transport{next: rt}},
		MaxRetries:        &retries,
		Model:             settings.ModelID,
		Store:             &store,
		ParallelToolCalls: &parallel,
		Include:           []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent},
	}
	if settings.ReasoningEffort != "" {
		cfg.Reasoning = reasoning(settings.ReasoningEffort)
	}
	model, err := agenticopenai.NewResponsesModel(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Client{model: model, clock: d.Clock, log: d.Log, replay: d.Gen.Settings().Replay}, nil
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
