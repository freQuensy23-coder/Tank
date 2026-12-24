package app

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/agent/sessionimport"
	"github.com/freQuensy23-coder/Tank/internal/calibration"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/cutover"
	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/decision1"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/reaction"
	"github.com/freQuensy23-coder/Tank/internal/review"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
	"github.com/freQuensy23-coder/Tank/internal/truth"
)

func (a *App) Review() (*review.Service, error) {
	return review.New(review.Deps{Store: a.Store, ClickHouse: a.ClickHouse, Clock: a.Clock})
}

func (a *App) Market() (*market.Service, error) {
	capture, err := a.CaptureClient()
	if err != nil {
		return nil, err
	}
	return market.New(market.Deps{
		Store: a.Store, ClickHouse: a.ClickHouse, Gen: a.Gen, Clock: a.Clock, Log: a.Log, Capture: capture,
	})
}

func (a *App) Reaction() (_ *reaction.Service, done func(), err error) {
	prices, err := a.Market()
	if err != nil {
		return nil, nil, err
	}
	engine, err := truth.New(truth.Deps{
		Store: a.Store, ClickHouse: a.ClickHouse, Gen: a.Gen, Clock: a.Clock, IDs: a.IDs, Log: a.Log, Market: prices,
	})
	if err != nil {
		return nil, nil, err
	}
	made, err := reaction.New(reaction.Deps{Store: a.Store, Truth: engine, Gen: a.Gen, Clock: a.Clock})
	if err != nil {
		engine.Close()
		return nil, nil, err
	}
	return made, engine.Close, nil
}

func (a *App) commandChats(ctx context.Context) (Chats, error) {
	client, err := a.Telegram()
	if err != nil {
		return Chats{}, err
	}
	return a.Chats(ctx, client)
}

func (a *App) SourceCommands(ctx context.Context) (*sources.Service, error) {
	chats, err := a.commandChats(ctx)
	if err != nil {
		return nil, err
	}
	cards, policy, err := a.opsCards(chats)
	if err != nil {
		return nil, err
	}
	return a.sources(sources.Deps{Budgets: ratebudget.New(a.Clock), SourcePolicy: policy, OpsCards: cards})
}

type noSessions struct{ contracts.Sessions }

func (a *App) Reanalysis(ctx context.Context) (*pipeline.Pipeline, error) {
	chats, err := a.commandChats(ctx)
	if err != nil {
		return nil, err
	}
	cards, _, err := a.opsCards(chats)
	if err != nil {
		return nil, err
	}
	return pipeline.New(pipeline.Deps{Store: a.Store, Gen: a.Gen, Clock: a.Clock, Log: a.Log, Sessions: noSessions{}, OpsCards: cards})
}

func (a *App) TokenSheets() (*tokensheet.Service, error) {
	box, err := outbox.New(outbox.Deps{Store: a.Store, Clock: a.Clock})
	if err != nil {
		return nil, err
	}
	return tokensheet.New(tokensheet.Deps{Store: a.Store, Gen: a.Gen, Clock: a.Clock, Outbox: box})
}

func (a *App) Calibration() (*calibration.Service, error) {
	classifier, err := decision1.New(decision1.Deps{Gen: a.Gen, Transport: a.Transport})
	if err != nil {
		return nil, err
	}
	views, err := pipeline.NewViews(a.Gen)
	if err != nil {
		return nil, err
	}
	policy, err := sources.NewPolicy(a.Gen)
	if err != nil {
		return nil, err
	}
	return calibration.New(calibration.Deps{Classifier: classifier, Pipeline: views, Policy: policy, Gen: a.Gen})
}

func (a *App) Cutover(chats map[string]int64) (*cutover.Cutover, error) {
	configured, err := a.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	settings := a.Gen.Settings()
	return cutover.New(cutover.Deps{
		DatabaseURL: settings.DatabaseURL.Reveal(), DataDir: settings.DataDir, Sources: configured,
		Chats: a.cutoverChats(chats), Build: a.Gen.CodeVersion(), Clock: a.Clock, Log: a.Log,
	})
}

func (a *App) MarketCutover(chunkRows uint64) (*ch.Cutover, error) {
	return ch.New(ch.Deps{
		ClickHouse: a.ClickHouse, Clock: a.Clock, Log: a.Log, Retention: marketdb.ApplyRetention, ChunkRows: chunkRows,
	})
}

func (a *App) SessionImport(chats map[string]int64) (*sessionimport.Importer, error) {
	configured, err := a.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	agent, err := a.Gen.Agent()
	if err != nil {
		return nil, err
	}
	settings := a.Gen.Settings()
	return sessionimport.New(sessionimport.Deps{
		DatabaseURL: settings.DatabaseURL.Reveal(), DataDir: settings.DataDir, Sources: configured,
		Chats: a.cutoverChats(chats), Secrets: a.Secrets, CompactionTokens: agent.CompactionTokens,
		Build: a.Gen.CodeVersion(), Clock: a.Clock, Log: a.Log,
	})
}

func (a *App) cutoverChats(names map[string]int64) pg.Chats {
	settings := a.Gen.Settings()
	return pg.Chats{Alerts: settings.TelegramAlertsChat, Ops: settings.TelegramOpsChat, Names: names}
}
