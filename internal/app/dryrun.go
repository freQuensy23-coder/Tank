package app

import (
	"context"
	"errors"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision1"
	"github.com/freQuensy23-coder/Tank/internal/dryrun"
	"github.com/freQuensy23-coder/Tank/internal/inbox"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/opsnotice"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/sources"
)

type DryRunOptions struct {
	ServerURL, SandboxHost string
	Parallel               int
}

type rehearsal struct {
	app         *App
	sandboxHost string
	gateway     contracts.ModelGateway
	searcher    contracts.Searcher
	pages       contracts.PageFetcher
	policy      *sources.Policy
}

func (a *App) DryRunRoute(ctx context.Context, o DryRunOptions, items []dryrun.Item, scores bool) (dryrun.Routing, error) {
	r, err := a.rehearsal(o)
	if err != nil {
		return dryrun.Routing{}, err
	}
	return dryrun.Route(ctx, r.deps(o), items, scores)
}

func (a *App) DryRunDecide(ctx context.Context, o DryRunOptions, items []dryrun.Item) (_ []dryrun.Outcome, err error) {
	r, err := a.rehearsal(o)
	if err != nil {
		return nil, err
	}
	agentSettings, err := a.Gen.Agent()
	if err != nil {
		return nil, err
	}
	if agentSettings.UsesCodexGateway() {
		gw, err := a.Gateway()
		if err != nil {
			return nil, err
		}
		r.gateway = gw
		if err := r.gateway.Preflight(ctx); err != nil {
			return nil, err
		}
	}
	serving, stop := context.WithCancelCause(ctx)
	var gateway sync.WaitGroup
	if r.gateway != nil {
		gateway.Go(func() {
			if failed := r.gateway.Run(serving); failed != nil {
				stop(failed)
			}
		})
	}
	defer gateway.Wait()
	defer stop(nil)
	outcomes, err := dryrun.Decide(serving, r.deps(o), items)
	if err != nil && ctx.Err() == nil {
		err = errors.Join(err, context.Cause(serving))
	}
	return outcomes, err
}

func (a *App) rehearsal(o DryRunOptions) (*rehearsal, error) {
	password := redact.URLPassword(o.ServerURL)
	a.Secrets.Add(password, redact.Unquote(password))
	policy, err := sources.NewPolicy(a.Gen)
	if err != nil {
		return nil, err
	}
	search, pages, err := a.web(dryrun.NoCapture{}, a.Transport)
	return &rehearsal{app: a, sandboxHost: o.SandboxHost, searcher: search, pages: pages, policy: policy}, err
}

func (r *rehearsal) deps(o DryRunOptions) dryrun.Deps {
	return dryrun.Deps{
		ServerURL: o.ServerURL, Parallel: o.Parallel, Clock: r.app.Clock, IDs: r.app.IDs, Log: r.app.Log, Policy: r.policy, Build: r.services,
	}
}

func (r *rehearsal) generation(on *dryrun.World) (*config.Generation, error) {
	settings := r.app.Gen.Settings()
	settings.DatabaseURL = config.Secret(on.DatabaseURL)
	settings.TelegramToken, settings.TelegramAlertsChat, settings.TelegramOpsChat = "", "", ""
	settings.Sandbox.Host, settings.Sandbox.Database = r.sandboxHost, on.Database
	settings.Sandbox.DatabaseURL = settings.AgentDatabaseURL()
	gen, err := config.Resolve(settings)
	if err != nil {
		return nil, err
	}
	if ag, ok := r.app.Gen.AgentOverride(); ok {
		gen = gen.WithAgent(ag)
	}
	return gen, nil
}

func (r *rehearsal) services(ctx context.Context, on *dryrun.World) (_ *dryrun.Services, err error) {
	gen, err := r.generation(on)
	if err != nil {
		return nil, err
	}
	w, err := r.world(gen, on)
	if err != nil {
		return nil, err
	}
	if on.Agent {
		box, err := sandbox.New(sandbox.Deps{Gen: gen, Clock: r.app.Clock, Log: r.app.Log, Name: r.app.SandboxName})
		if err != nil {
			return nil, err
		}
		w.sandbox = box
		if err := w.sandbox.Ready(ctx); err != nil {
			return nil, errors.Join(err, w.sandbox.Close(ctx))
		}
	}
	p, err := w.assemble()
	if err != nil {
		if w.sandbox != nil {
			err = errors.Join(err, w.sandbox.Close(ctx))
		}
		return nil, err
	}
	return &dryrun.Services{
		Pipeline: p.pipeline, Sessions: p.sessions, Sender: p.sender,
		Close: func(ctx context.Context, sessions []string) error {
			p.truth.Close()
			return removeSessions(ctx, w.sandbox, sessions)
		},
	}, nil
}

func removeSessions(ctx context.Context, box contracts.Sandbox, sessions []string) error {
	if box == nil {
		return nil
	}
	var problems []error
	for _, session := range sessions {
		problems = append(problems, box.Remove(ctx, session))
	}
	return errors.Join(append(problems, box.Close(ctx))...)
}

func (r *rehearsal) world(gen *config.Generation, on *dryrun.World) (*world, error) {
	a, client := r.app, &dryrun.Recorder{}
	box, err := outbox.New(outbox.Deps{Store: on.Store, Clock: on.Clock})
	if err != nil {
		return nil, err
	}
	cards, err := opscard.New(opscard.Deps{Gen: gen, Clock: on.Clock, Policy: r.policy, OpsChat: fakeOpsChat})
	if err != nil {
		return nil, err
	}
	notices, err := opsnotice.New(opsnotice.Deps{
		Store: on.Store, Gen: gen, Log: a.Log, Outbox: box, ClickHouse: a.ClickHouse, Items: &runningItems{}, OpsChat: fakeOpsChat,
	})
	if err != nil {
		return nil, err
	}
	letters, err := inbox.New(inbox.Deps{
		Store: on.Store, Gen: gen, Clock: on.Clock, Log: a.Log, Outbox: box, Client: client,
		AlertsChat: fakeAlertsChat, OpsChat: fakeOpsChat,
	})
	if err != nil {
		return nil, err
	}
	var classifier contracts.Classifier = dryrun.Everything{}
	if on.Scores {
		if classifier, err = decision1.New(decision1.Deps{Gen: gen, Transport: a.Transport}); err != nil {
			return nil, err
		}
	}
	return &world{
		gen: gen, store: on.Store, clickhouse: a.ClickHouse, clock: on.Clock, ids: on.IDs, log: a.Log, secrets: a.Secrets,
		chats: Chats{Alerts: fakeAlertsChat, Ops: fakeOpsChat}, capture: dryrun.NoCapture{}, classifier: classifier,
		searcher: on.Searcher(r.searcher), pages: on.Pages(r.pages), telegram: client, opsCards: cards, notices: notices,
		outbox: box, answers: letters, files: letters, gateway: r.gateway, transport: a.Transport, env: a.Environment, note: on.Note,
	}, nil
}
