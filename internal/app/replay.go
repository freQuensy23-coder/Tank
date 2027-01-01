package app

import (
	"context"
	"errors"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/codexgw"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
)

const (
	fakeAlertsChat = -1
	fakeOpsChat    = -2
)

func (a *App) Replay(ctx context.Context, c *replay.Case, mode replay.Mode, databaseURL string) (*replay.Report, error) {
	return replay.Run(ctx, c, mode, replay.Deps{
		Gen: a.Gen, DatabaseURL: databaseURL, ClickHouse: a.ClickHouse, Build: a.replayServices, Log: a.Log,
	})
}

func (a *App) replayServices(ctx context.Context, r *replay.World) (*replay.Services, error) {
	box, err := outbox.New(outbox.Deps{Store: r.Store, Clock: r.Clock})
	if err != nil {
		return nil, err
	}
	policy, err := sources.NewPolicy(r.Gen)
	if err != nil {
		return nil, err
	}
	parser, err := sourceparse.New(sourceparse.Deps{})
	if err != nil {
		return nil, err
	}
	w := &world{
		gen: r.Gen, store: r.Store, clickhouse: r.ClickHouse, clock: r.Clock, ids: r.IDs, log: r.Log, secrets: a.Secrets,
		chats: Chats{Alerts: fakeAlertsChat, Ops: fakeOpsChat}, capture: r.Capture, classifier: r.Classifier,
		searcher: r.Searcher, pages: r.PageFetcher, telegram: r.Telegram, opsCards: r.OpsCards, notices: r.Notices,
		outbox: box, tools: r.Tools, transport: a.Transport, env: a.Environment,
	}
	agent := &replayAgent{stop: func() {}}
	if r.Mode == replay.FreshSession {
		if err := agent.start(ctx, a, r, w); err != nil {
			return nil, errors.Join(err, agent.close(ctx, nil))
		}
	}
	p, err := w.assemble()
	if err != nil {
		return nil, errors.Join(err, agent.close(ctx, nil))
	}
	return &replay.Services{
		Dispatcher: p.dispatcher, TokenSheets: p.sheets, SourcePolicy: policy, SourceParser: parser, Sessions: p.sessions,
		Pipeline: p.pipeline, Timer: p.timer, Sender: p.sender,
		Close: func(ctx context.Context, sessions []string) error {
			p.truth.Close()
			return agent.close(ctx, sessions)
		},
	}, nil
}

type replayAgent struct {
	sandbox contracts.Sandbox
	stop    context.CancelFunc
	running sync.WaitGroup
	failure error
}

func (g *replayAgent) start(ctx context.Context, a *App, r *replay.World, w *world) (err error) {
	var agentSettings config.AgentSettings
	if a.Capabilities.Agent != nil {
		agentSettings = *a.Capabilities.Agent
	} else {
		var err error
		agentSettings, err = r.Gen.Agent()
		if err != nil {
			return err
		}
	}
	w.agentCfg = &agentSettings
	if agentSettings.UsesCodexGateway() {
		gw, err := codexgw.New(codexgw.Deps{
			Gen: r.Gen, Clock: a.Clock, Log: a.Log, Transport: a.Transport, AllowedModel: agentSettings.ModelID,
		})
		if err != nil {
			return err
		}
		w.gateway = gw
		if err := w.gateway.Preflight(ctx); err != nil {
			return err
		}
	}
	box, err := sandbox.New(sandbox.Deps{Gen: r.Gen, Clock: a.Clock, Log: a.Log, Name: a.SandboxName})
	if err != nil {
		return err
	}
	g.sandbox = box
	if err := g.sandbox.Ready(ctx); err != nil {
		return err
	}
	w.sandbox = g.sandbox
	if w.gateway != nil {
		serving, stop := context.WithCancel(context.WithoutCancel(ctx))
		g.stop = stop
		g.running.Go(func() { g.failure = w.gateway.Run(serving) })
	}
	return nil
}

func (g *replayAgent) close(ctx context.Context, sessions []string) error {
	g.stop()
	g.running.Wait()
	return errors.Join(g.failure, removeSessions(ctx, g.sandbox, sessions))
}
