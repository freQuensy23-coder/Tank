package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/agent/loop"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/telegram"
)

const (
	fewestConnections = 1
	mostConnections   = 16
)

type Capabilities struct {
	Agent                  *config.AgentSettings
	Model                  loop.Model
	ModelGateway           contracts.ModelGateway
	Sandbox                contracts.Sandbox
	WrapSandbox            func(contracts.Sandbox) contracts.Sandbox
	DisableBrowser         bool
	Searcher               contracts.Searcher
	PageFetcher            contracts.PageFetcher
	Classifier             contracts.Classifier
	Telegram               contracts.TelegramClient
	Capture                contracts.Capture
	Prompts                contracts.Prompts
	PromptNote             string
	ExtraToolSets          []contracts.ToolSet
	WrapTools              func(contracts.ToolSet) contracts.ToolSet
	DisableSources         bool
	DisableSupply          bool
	DisableTelegramPolling bool
}

type Options struct {
	Environment    config.Source
	DotEnv         string
	Stderr         io.Writer
	Clock          clock.Clock
	Transport      http.RoundTripper
	Capture        captureclient.Deps
	MarketDatabase string
	SandboxName    string
	Generation     *config.Generation
	FixedChats     *Chats
	Capabilities   Capabilities
}

type App struct {
	Options
	Gen        *config.Generation
	Log        *slog.Logger
	Secrets    *redact.Set
	IDs        clock.IDGen
	Store      *store.Store
	ClickHouse *clickhouse.Client
}

func Load(o Options) (*App, error) {
	if o.Environment == nil {
		o.Environment = config.Environ()
	}
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	a := &App{Options: o, Secrets: redact.NewSet(), IDs: clock.SystemIDs{Clock: o.Clock}}
	if o.Capabilities.Agent != nil && o.Capabilities.Agent.APIKey != "" {
		a.Secrets.Add(o.Capabilities.Agent.APIKey)
	}
	a.Log = slog.New(redact.NewHandler(o.Stderr, a.Secrets, slog.LevelInfo))
	if o.Generation != nil {
		a.Gen = o.Generation
		a.Secrets.Add(o.Generation.Settings().Secrets()...)
		return a, nil
	}
	var dotenv config.Source
	if o.DotEnv != "" {
		var err error
		if dotenv, err = config.DotEnv(o.DotEnv); err != nil {
			return nil, err
		}
	}
	settings, err := config.Load(o.Environment, dotenv, a.Log)
	if err != nil {
		return nil, err
	}
	a.Secrets.Add(settings.Secrets()...)
	if a.Gen, err = config.Resolve(settings); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *App) AgentSettings() (config.AgentSettings, error) {
	if a.Capabilities.Agent != nil {
		return *a.Capabilities.Agent, nil
	}
	return a.Gen.Agent()
}

func (a *App) OpenStore(ctx context.Context) (err error) {
	a.Store, err = store.Open(ctx, store.Config{
		URL: a.Gen.Settings().DatabaseURL.Reveal(), MinConn: fewestConnections, MaxConn: mostConnections,
		Clock: a.Clock, Log: a.Log,
	})
	return err
}

func (a *App) OpenClickHouse() (err error) {
	settings := a.Gen.Settings()
	if settings.ClickHouseURL == "" {
		return fault.Value("TANK_CLICKHOUSE_URL is not set")
	}
	var password *string
	if known := settings.TankDBPassword.Reveal(); known != "" {
		password = &known
	}
	a.ClickHouse, err = clickhouse.New(settings.ClickHouseURL, nil, password, a.MarketDatabase)
	return err
}

func (a *App) Open(ctx context.Context) error {
	if err := a.OpenClickHouse(); err != nil {
		return err
	}
	return a.OpenStore(ctx)
}

func (a *App) Close() {
	if a.Store != nil {
		a.Store.Close()
	}
	if a.ClickHouse != nil {
		a.ClickHouse.Close()
	}
}

type Chats struct{ Alerts, Ops int64 }

func (a *App) Telegram() (contracts.TelegramClient, error) {
	if a.Gen.Settings().TelegramToken == "" {
		return nil, nil
	}
	return telegram.New(telegram.Deps{Gen: a.Gen, Transport: a.Transport})
}

func (a *App) Chats(ctx context.Context, client contracts.TelegramClient) (found Chats, err error) {
	settings := a.Gen.Settings()
	if found.Alerts, err = chat(ctx, client, settings.TelegramAlertsChat); err != nil {
		return Chats{}, err
	}
	if found.Ops, err = chat(ctx, client, settings.TelegramOpsChat); err != nil {
		return Chats{}, err
	}
	return found, nil
}

func chat(ctx context.Context, client contracts.TelegramClient, name string) (int64, error) {
	if id, err := strconv.ParseInt(name, 10, 64); err == nil {
		return id, nil
	}
	if name == "" || client == nil {
		return 0, nil
	}
	return client.Chat(ctx, name)
}
