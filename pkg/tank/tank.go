// Package tank exposes Tank's production core runtime as a clean, importable Go library.
//
// Production (`cmd/tank`), offline LLM benchmarks (`benchmark/cmd/tank-bench`), fast e2e tests,
// and non-crypto domain experiments (e.g. US equities, oil/commodities) all import this same
// package and inject their capabilities (LLM, web search/fetch, sandbox, delivery sink, market
// data, tracked assets, prompts) without overlays, patches, or code duplication.
package tank

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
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
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/serve"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
	"gopkg.in/yaml.v3"
)

// Spec defines everything injected into the production Tank core.
// Every field is optional; omitted capabilities fall back to Tank's production adapters.
type Spec struct {
	// Configuration source: either Environment/DotEnv/ConfigDir or in-memory ConfigFiles,
	// optionally modified in-memory by Overrides, Model, Prompt, and Domain.
	Environment map[string]string
	DotEnv      string
	ConfigDir   string
	ConfigFiles map[string][]byte
	Overrides   map[string][]byte

	// High-level overrides (applied cleanly in-memory without touching disk).
	Model          string
	Prompt         string
	PromptNote     string
	Domain         *DomainSpec
	DatabaseURL    string
	ClickHouseURL  string
	MarketDatabase string
	DataDir        string
	SandboxName    string
	AlertsChatID   int64
	OpsChatID      int64

	// Pluggable capabilities.
	LLM                    LLM
	WebSearch              Searcher
	WebFetch               PageFetcher
	Sandbox                Sandbox
	DisableBrowser         bool
	Delivery               DeliverySink
	Classifier             Classifier
	DisableCapture         bool
	Clock                  Clock
	Transport              http.RoundTripper
	StubCaptureResolver    bool
	DisableSources         bool
	DisableSupply          bool
	DisableTelegramPolling bool

	Stderr io.Writer
}

// Engine wraps Tank's real production core (*app.App) configured with a Spec.
type Engine struct {
	app  *app.App
	spec Spec
}

// NewsItem is a normalized article/headline that can be injected directly into Tank.
type NewsItem struct {
	SourceID    string
	Title       string
	Body        string
	URL         string
	PublishedAt time.Time
	// BypassFilter sets relevance=1.0 so the item skips Decision-1 and goes straight to routing/agent.
	BypassFilter bool
}

// Decision mirrors a recorded tank.decisions row produced by the agent.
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

// PromptPreview exposes the assembled system prompt and active tool names (useful for tests).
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

// New builds a production Tank Engine from Spec without mutating any files on disk.
func New(spec Spec) (*Engine, error) {
	opts, err := buildAppOptions(spec)
	if err != nil {
		return nil, err
	}
	loaded, err := app.Load(opts)
	if err != nil {
		return nil, err
	}
	return &Engine{app: loaded, spec: spec}, nil
}

// RunCLI executes the full production Tank CLI (`serve`, `doctor`, etc.) with Spec's capabilities.
func RunCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, spec Spec) int {
	if spec.Stderr == nil {
		spec.Stderr = stderr
	}
	opts, err := buildAppOptions(spec)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "tank config error: %v\n", err)
		return 2
	}
	return cli.Main(ctx, args, stdin, stdout, stderr, opts)
}

// Run runs the full production Tank supervision loop (`serve.Run`) until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	return serve.Run(ctx, e.app)
}

// ModelID returns the effective LLM model_id configured for this Engine.
func (e *Engine) ModelID() (string, error) {
	ag, err := e.app.Gen.Agent()
	if err != nil {
		return "", err
	}
	return ag.ModelID, nil
}

// PreviewPrompt assembles Tank's real system prompt and active tool schema list without starting DBs.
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
		sb = NewMemorySandbox(nil).asContract()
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

// SubmitNews directly injects a news article into Tank's PostgreSQL inbox (`tank.items`)
// so programmatic tests and benchmarks do not require RSS/Apify feed polling.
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

// Decisions returns all decisions recorded by the agent in `tank.decisions`.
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

// Close releases open database connections.
func (e *Engine) Close() {
	if e.app != nil {
		e.app.Close()
	}
}

func buildAppOptions(spec Spec) (app.Options, error) {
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

	// Build overrides map (Domain -> Model -> Prompt -> explicit Overrides).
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
	if spec.ConfigFiles != nil || len(overrides) > 0 || spec.Model != "" {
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
		if spec.Model != "" {
			patchedAgent, err := patchAgentModelYAML(base, overrides, spec.Model)
			if err != nil {
				return app.Options{}, err
			}
			overrides["agent.yaml"] = patchedAgent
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
		DisableSources:         spec.DisableSources,
		DisableSupply:          spec.DisableSupply,
		DisableTelegramPolling: spec.DisableTelegramPolling,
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
		caps.Sandbox = spec.Sandbox.asContract()
	}
	if spec.Delivery != nil {
		caps.Telegram = spec.Delivery.asContract()
	}
	if spec.Classifier != nil {
		caps.Classifier = &classifierAdapter{inner: spec.Classifier}
	}
	if spec.DisableCapture {
		caps.Capture = noCapture{}
	}

	var chats *app.Chats
	if spec.AlertsChatID != 0 || spec.OpsChatID != 0 {
		c := app.Chats{Alerts: spec.AlertsChatID, Ops: spec.OpsChatID}
		if c.Alerts == 0 {
			c.Alerts = -1001
		}
		if c.Ops == 0 {
			c.Ops = -1002
		}
		chats = &c
	} else if spec.Delivery != nil {
		chats = &app.Chats{Alerts: -1001, Ops: -1002}
	}

	captureDeps := captureclient.Deps{Transport: spec.Transport}
	if spec.StubCaptureResolver {
		captureDeps.Resolver = stubResolver{}
	}

	return app.Options{
		Environment:    envSrc,
		DotEnv:         spec.DotEnv,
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

func patchAgentModelYAML(base *config.Generation, overrides map[string][]byte, modelID string) ([]byte, error) {
	raw, ok := overrides["agent.yaml"]
	if !ok {
		var err error
		raw, err = base.Bytes("agent.yaml")
		if err != nil {
			raw = []byte("prompt_version: baseline-5.0-one-decision\nmodel_id: " + modelID + "\nreasoning_effort: medium\n")
		}
	}
	doc := map[string]any{}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	doc["model_id"] = strings.TrimSpace(modelID)
	return yaml.Marshal(doc)
}

// Helper to suppress unused imports if needed.
var _ = os.ErrNotExist
var _ = json.RawMessage(nil)
var _ = record.Record(nil)
