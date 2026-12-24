package app

import (
	"context"
	"errors"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/codexgw"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
)

const (
	replayAlertsChat = -1
	replayOpsChat    = -2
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
		chats: Chats{Alerts: replayAlertsChat, Ops: replayOpsChat}, capture: r.Capture, classifier: r.Classifier,
		searcher: r.Searcher, pages: r.PageFetcher, telegram: r.Telegram, opsCards: r.OpsCards, notices: r.Notices,
		outbox: box, tools: r.Tools,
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
	sandbox *sandbox.Sandbox
	stop    context.CancelFunc
	running sync.WaitGroup
	failure error
}

func (g *replayAgent) start(ctx context.Context, a *App, r *replay.World, w *world) (err error) {
	if w.gateway, err = codexgw.New(codexgw.Deps{Gen: r.Gen, Clock: a.Clock, Log: a.Log, Transport: a.Transport}); err != nil {
		return err
	}
	if err := w.gateway.Preflight(ctx); err != nil {
		return err
	}
	if g.sandbox, err = sandbox.New(sandbox.Deps{Gen: r.Gen, Clock: a.Clock, Log: a.Log, Name: a.SandboxName}); err != nil {
		return err
	}
	if err := g.sandbox.Ready(ctx); err != nil {
		return err
	}
	w.sandbox = g.sandbox
	serving, stop := context.WithCancel(context.WithoutCancel(ctx))
	g.stop = stop
	g.running.Go(func() { g.failure = w.gateway.Run(serving) })
	return nil
}

func (g *replayAgent) close(ctx context.Context, sessions []string) error {
	g.stop()
	g.running.Wait()
	if g.sandbox == nil {
		return g.failure
	}
	problems := []error{g.failure}
	for _, session := range sessions {
		problems = append(problems, g.sandbox.Remove(ctx, session))
	}
	return errors.Join(append(problems, g.sandbox.Close(ctx))...)
}
