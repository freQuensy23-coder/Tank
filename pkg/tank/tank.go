package tank

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/agent/prompt"
	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/cli"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/serve"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

type Spec struct {
	Environment map[string]string
	ConfigDir   string
	ConfigFiles map[string][]byte
	Overrides   map[string][]byte

	Model          string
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
	ag, err := e.app.AgentSettings()
	if err != nil {
		return "", err
	}
	return ag.ModelID, nil
}

func (e *Engine) PreviewPrompt(ctx context.Context) (PromptPreview, error) {
	ag, err := e.app.AgentSettings()
	if err != nil {
		return PromptPreview{}, err
	}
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
		Agent:        &ag,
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

func buildAppOptions(spec Spec, standalone bool, dotEnv string, stubResolverEnabled bool) (app.Options, error) {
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
	if spec.ConfigFiles != nil || len(overrides) > 0 {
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
	}

	caps := app.Capabilities{
		DisableBrowser:         spec.DisableBrowser,
		PromptNote:             spec.PromptNote,
		DisableSources:         standalone,
		DisableSupply:          standalone,
		DisableTelegramPolling: standalone,
	}
	if spec.LLM != nil {
		if provider, ok := spec.LLM.(*configuredLLM); ok {
			ag := provider.agent
			caps.Agent = &ag
			if !ag.UsesCodexGateway() && provider.transport != nil {
				clientClk := clk
				if provider.clock != nil {
					clientClk = provider.clock
				}
				nativeClient, err := llm.New(context.Background(), llm.Deps{
					Config: llm.Config{
						Model:             ag.ModelID,
						Protocol:          ag.Protocol,
						BaseURL:           ag.BaseURL,
						APIKey:            ag.APIKey,
						ReasoningEffort:   ag.ReasoningEffort,
						SessionHeader:     ag.SessionHeader,
						Headers:           ag.Headers,
						MaxOutputTokens:   ag.MaxOutputTokens,
						PreserveReasoning: ag.PreserveReasoning,
					},
					Transport: provider.transport,
					Clock:     clientClk,
				})
				if err != nil {
					return app.Options{}, err
				}
				caps.Model = nativeClient
			}
		} else {
			caps.Model = &llmAdapter{inner: spec.LLM}
			modelID := strings.TrimSpace(spec.Model)
			if modelID == "" {
				modelID = "custom"
			}
			caps.Agent = &config.AgentSettings{
				ModelID:          modelID,
				MaxRunning:       config.DefaultMaxRunning,
				CompactionTokens: config.DefaultCompactionTokens,
			}
		}
	} else if modelID := strings.TrimSpace(spec.Model); modelID != "" {
		caps.Agent = &config.AgentSettings{
			ModelID:          modelID,
			Protocol:         config.ProtocolResponses,
			MaxRunning:       config.DefaultMaxRunning,
			CompactionTokens: config.DefaultCompactionTokens,
		}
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
