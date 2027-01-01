package tank

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/prompt"
	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/cli"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/serve"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	ProtocolResponses       = config.ProtocolResponses
	ProtocolChatCompletions = config.ProtocolChatCompletions
	ProtocolAnthropic       = config.ProtocolAnthropic
)

type ModelConfig struct {
	Model             string
	Protocol          string
	BaseURL           string
	APIKey            string
	ReasoningEffort   string
	ResearchEffort    string
	SessionHeader     string
	Headers           map[string]string
	MaxOutputTokens   int
	PreserveReasoning bool
	CacheControl      string
}

type Spec struct {
	Environment map[string]string
	ConfigDir   string
	ConfigFiles map[string][]byte
	Overrides   map[string][]byte

	Model          string
	ModelConfig    *ModelConfig
	Prompt         string
	PromptNote     string
	Domain         *DomainSpec
	DatabaseURL    string
	ClickHouseURL  string
	MarketDatabase string
	DataDir        string
	SandboxName    string

	LLM            LLM
	WebSearch      Searcher
	WebFetch       PageFetcher
	Sandbox        Sandbox
	DisableBrowser bool
	Tools          []Tool
	Delivery       DeliverySink
	Classifier     Classifier
	Clock          Clock
	Transport      http.RoundTripper

	Stderr io.Writer
}

type ServiceSpec struct {
	Spec
	DotEnv              string
	StubCaptureResolver bool
}

type Engine struct {
	app  *app.App
	spec Spec
}

type NewsItem struct {
	SourceID    string
	Title       string
	Body        string
	URL         string
	PublishedAt time.Time

	BypassFilter bool
}

type Decision struct {
	DecisionID string
	EventID    string
	ItemID     *string
	Send       bool
	Text       *string
	SourceURL  *string
	Reason     string
	Model      string
	CreatedAt  time.Time
}

type PromptPreview struct {
	System    string
	ToolNames []string
	Version   string
}

type mapEnv struct {
	overlay map[string]string
	base    config.Source
}

func (m mapEnv) Lookup(name string) (string, bool) {
	if v, ok := m.overlay[name]; ok {
		return v, true
	}
	if m.base != nil {
		return m.base.Lookup(name)
	}
	return "", false
}

func New(spec Spec) (*Engine, error) {
	opts, err := buildAppOptions(spec, true, "", false)
	if err != nil {
		return nil, err
	}
	loaded, err := app.Load(opts)
	if err != nil {
		return nil, err
	}
	return &Engine{app: loaded, spec: spec}, nil
}

func RunCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, svc ServiceSpec) int {
	spec := svc.Spec
	if spec.Stderr == nil {
		spec.Stderr = stderr
	}
	opts, err := buildAppOptions(spec, false, svc.DotEnv, svc.StubCaptureResolver)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "tank config error: %v\n", err)
		return 2
	}
	return cli.Main(ctx, args, stdin, stdout, stderr, opts)
}

func (e *Engine) Run(ctx context.Context) error {
	return serve.Run(ctx, e.app)
}

func (e *Engine) ModelID() (string, error) {
	ag, err := e.app.Gen.Agent()
	if err != nil {
		return "", err
	}
	return ag.ModelID, nil
}

func (e *Engine) PreviewPrompt(ctx context.Context) (PromptPreview, error) {
	names, err := identity.New(identity.Deps{Gen: e.app.Gen})
	if err != nil {
		return PromptPreview{}, err
	}
	contract, err := toolargs.New(toolargs.Deps{Gen: e.app.Gen, Identity: names})
	if err != nil {
		return PromptPreview{}, err
	}
	var sb contracts.Sandbox
	if e.app.Capabilities.Sandbox != nil {
		sb = e.app.Capabilities.Sandbox
	} else {
		sb = &sandboxBridge{inner: NewMemorySandbox(nil)}
	}
	if e.app.Capabilities.WrapSandbox != nil {
		sb = e.app.Capabilities.WrapSandbox(sb)
	}
	pb, err := prompt.New(prompt.Deps{
		Gen:          e.app.Gen,
		ToolContract: contract,
		Sandbox:      sb,
		Note:         e.app.Capabilities.PromptNote,
	})
	if err != nil {
		return PromptPreview{}, err
	}
	bundle, err := pb.Build(ctx)
	if err != nil {
		return PromptPreview{}, err
	}
	toolNames := make([]string, 0, len(bundle.Tools))
	for _, t := range bundle.Tools {
		toolNames = append(toolNames, t.Name)
	}
	return PromptPreview{
		System:    bundle.System,
		ToolNames: toolNames,
		Version:   bundle.Version,
	}, nil
}

func (e *Engine) SubmitNews(ctx context.Context, item NewsItem) (string, error) {
	if e.app.Store == nil {
		if err := e.app.OpenStore(ctx); err != nil {
			return "", err
		}
	}
	sourceID := item.SourceID
	if sourceID == "" {
		sourceID = "S33"
	}
	now := e.app.Clock.Now().UTC()
	pub := item.PublishedAt
	if pub.IsZero() {
		pub = now
	}
	urlStr := item.URL
	if urlStr == "" {
		urlStr = "https://news.local/items/" + e.app.IDs.NewID("ITM-")
	}
	extID := items.ExternalID(urlStr)
	itemID := items.ID(sourceID, extID)
	hash, err := items.ContentHash(record.Record{
		"source_id":   sourceID,
		"external_id": extID,
		"title":       item.Title,
		"text":        item.Body,
	})
	if err != nil {
		return "", err
	}
	pubTime := pub.UTC()
	row := rows.Item{
		ItemID:      itemID,
		SourceID:    sourceID,
		ExternalID:  extID,
		URL:         &urlStr,
		Title:       &item.Title,
		Body:        &item.Body,
		PublishedAt: &pubTime,
		ObservedAt:  now,
		Status:      rows.ItemNew,
		ContentHash: &hash,
		Priority:    1,
	}
	if item.BypassFilter {
		one := 1.0
		row.Relevance = &one
	}
	err = e.app.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Insert(ctx, tx, row)
		return err
	})
	return itemID, err
}

func (e *Engine) Decisions(ctx context.Context) ([]Decision, error) {
	if e.app.Store == nil {
		if err := e.app.OpenStore(ctx); err != nil {
			return nil, err
		}
	}
	const q = `SELECT decision_id, event_id, item_id, send, text, source_url, reason, model, created_at
FROM tank.decisions ORDER BY created_at`
	type dbRow struct {
		DecisionID string
		EventID    string
		ItemID     *string
		Send       bool
		Text       *string
		SourceURL  *string
		Reason     string
		Model      string
		CreatedAt  time.Time
	}
	got, err := store.Collect[dbRow](ctx, e.app.Store, q, nil)
	if err != nil {
		return nil, err
	}
	out := make([]Decision, len(got))
	for i, r := range got {
		out[i] = Decision(r)
	}
	return out, nil
}

func (e *Engine) Close() {
	if e.app != nil {
		e.app.Close()
	}
}

func resolveAgent(spec Spec) (*config.AgentSettings, error) {
	if spec.LLM != nil && spec.ModelConfig != nil {
		return nil, fault.Config("tank.Spec cannot set both LLM and ModelConfig")
	}
	if spec.LLM != nil {
		modelID := strings.TrimSpace(spec.Model)
		if modelID == "" {
			modelID = "custom"
		}
		return &config.AgentSettings{
			ModelID:          modelID,
			MaxRunning:       config.DefaultMaxRunning,
			CompactionTokens: config.DefaultCompactionTokens,
		}, nil
	}
	if mc := spec.ModelConfig; mc != nil {
		modelID := strings.TrimSpace(mc.Model)
		if legacy := strings.TrimSpace(spec.Model); legacy != "" {
			if modelID == "" {
				modelID = legacy
			} else if modelID != legacy {
				return nil, fault.Config("tank.Spec.Model (%s) conflicts with ModelConfig.Model (%s)", legacy, modelID)
			}
		}
		if modelID == "" {
			return nil, fault.Config("tank.ModelConfig.Model is required")
		}
		protocol := strings.TrimSpace(mc.Protocol)
		if protocol == "" {
			protocol = ProtocolResponses
		}
		if protocol != ProtocolResponses && protocol != ProtocolChatCompletions && protocol != ProtocolAnthropic {
			return nil, fault.Config("tank.ModelConfig.Protocol must be %s, %s, or %s", ProtocolResponses, ProtocolChatCompletions, ProtocolAnthropic)
		}
		baseURL := strings.TrimRight(strings.TrimSpace(mc.BaseURL), "/")
		if (protocol == ProtocolChatCompletions || protocol == ProtocolAnthropic) && baseURL == "" {
			return nil, fault.Config("tank.ModelConfig.BaseURL is required when Protocol is %s", protocol)
		}
		if mc.MaxOutputTokens < 0 {
			return nil, fault.Config("tank.ModelConfig.MaxOutputTokens must not be negative")
		}
		effort := strings.TrimSpace(mc.ReasoningEffort)
		research := strings.TrimSpace(mc.ResearchEffort)
		if research == "" {
			research = effort
		}
		return &config.AgentSettings{
			ModelID:           modelID,
			Protocol:          protocol,
			BaseURL:           baseURL,
			APIKey:            strings.TrimSpace(mc.APIKey),
			ReasoningEffort:   effort,
			ResearchEffort:    research,
			SessionHeader:     strings.TrimSpace(mc.SessionHeader),
			Headers:           maps.Clone(mc.Headers),
			MaxOutputTokens:   mc.MaxOutputTokens,
			PreserveReasoning: mc.PreserveReasoning,
			CacheControl:      strings.ToLower(strings.TrimSpace(mc.CacheControl)),
			MaxRunning:        config.DefaultMaxRunning,
			CompactionTokens:  config.DefaultCompactionTokens,
		}, nil
	}
	if modelID := strings.TrimSpace(spec.Model); modelID != "" {
		return &config.AgentSettings{
			ModelID:          modelID,
			Protocol:         ProtocolResponses,
			MaxRunning:       config.DefaultMaxRunning,
			CompactionTokens: config.DefaultCompactionTokens,
		}, nil
	}
	return nil, nil
}

func buildAppOptions(spec Spec, standalone bool, dotEnv string, stubResolverEnabled bool) (app.Options, error) {
	agentOverride, err := resolveAgent(spec)
	if err != nil {
		return app.Options{}, err
	}

	envOverlay := map[string]string{}
	for k, v := range spec.Environment {
		envOverlay[k] = v
	}
	if spec.ConfigDir != "" {
		envOverlay["TANK_CONFIG_DIR"] = spec.ConfigDir
	}
	if spec.DatabaseURL != "" {
		envOverlay["TANK_DATABASE_URL"] = spec.DatabaseURL
	}
	if spec.ClickHouseURL != "" {
		envOverlay["TANK_CLICKHOUSE_URL"] = spec.ClickHouseURL
	}
	if spec.DataDir != "" {
		envOverlay["TANK_DATA_DIR"] = spec.DataDir
	}

	envSrc := config.Source(mapEnv{overlay: envOverlay, base: config.Environ()})
	clk := clock.Clock(clock.System{})
	if spec.Clock != nil {
		clk = spec.Clock
	}

	overrides := map[string][]byte{}
	if spec.Domain != nil {
		domFiles, err := BuildDomainOverrides(*spec.Domain)
		if err != nil {
			return app.Options{}, err
		}
		for k, v := range domFiles {
			overrides[k] = v
		}
	}
	if spec.Prompt != "" {
		overrides["skills/tank-event-analyst/SKILL.md"] = []byte(spec.Prompt)
	}
	for k, v := range spec.Overrides {
		overrides[k] = v
	}

	var gen *config.Generation
	if spec.ConfigFiles != nil || len(overrides) > 0 || agentOverride != nil {
		settings, err := config.Load(envSrc, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			return app.Options{}, err
		}
		if spec.DataDir != "" {
			if abs, absErr := filepath.Abs(spec.DataDir); absErr == nil {
				settings.DataDir = abs
			}
		}
		var base *config.Generation
		if spec.ConfigFiles != nil {
			base, err = config.NewGeneration(settings, spec.ConfigFiles, "", "")
			if err != nil {
				return app.Options{}, err
			}
		} else {
			base, err = config.Resolve(settings)
			if err != nil {
				return app.Options{}, err
			}
		}
		if len(overrides) > 0 {
			gen, err = base.WithOverrides(settings, overrides)
			if err != nil {
				return app.Options{}, err
			}
		} else {
			gen = base
		}
		if agentOverride != nil {
			gen = gen.WithAgent(*agentOverride)
		}
	}

	caps := app.Capabilities{
		DisableBrowser:         spec.DisableBrowser,
		PromptNote:             spec.PromptNote,
		DisableSources:         standalone,
		DisableSupply:          standalone,
		DisableTelegramPolling: standalone,
	}
	if spec.LLM != nil {
		caps.Model = &llmAdapter{inner: spec.LLM}
	}
	if spec.WebSearch != nil {
		caps.Searcher = &searcherAdapter{inner: spec.WebSearch}
	}
	if spec.WebFetch != nil {
		caps.PageFetcher = &fetcherAdapter{inner: spec.WebFetch}
	}
	if spec.Sandbox != nil {
		caps.Sandbox = &sandboxBridge{inner: spec.Sandbox}
	}
	if extraBuiltins := convertTools(spec.Tools); len(extraBuiltins) > 0 {
		caps.WrapSandbox = func(sb contracts.Sandbox) contracts.Sandbox {
			return &extraToolsSandbox{Sandbox: sb, extra: extraBuiltins}
		}
	}
	var chats *app.Chats
	if spec.Delivery != nil || standalone {
		bridge := newDeliveryBridge(spec.Delivery)
		caps.Telegram = bridge
		chats = &app.Chats{Alerts: bridge.alertsID, Ops: bridge.opsID}
	}
	if spec.Classifier != nil {
		caps.Classifier = &classifierAdapter{inner: spec.Classifier}
	}
	if standalone {
		caps.Capture = noCapture{}
	}

	captureDeps := captureclient.Deps{Transport: spec.Transport}
	if stubResolverEnabled {
		captureDeps.Resolver = stubResolver{}
	}

	return app.Options{
		Environment:    envSrc,
		DotEnv:         dotEnv,
		Stderr:         spec.Stderr,
		Clock:          clk,
		Transport:      spec.Transport,
		Capture:        captureDeps,
		MarketDatabase: spec.MarketDatabase,
		SandboxName:    spec.SandboxName,
		Generation:     gen,
		FixedChats:     chats,
		Capabilities:   caps,
	}, nil
}
