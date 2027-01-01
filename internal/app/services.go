package app

import (
	"context"
	"errors"
	"net/http"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/codexgw"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision1"
	"github.com/freQuensy23-coder/Tank/internal/inbox"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/opsnotice"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/supply"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/truth"
	"github.com/freQuensy23-coder/Tank/internal/webpage"
	"github.com/freQuensy23-coder/Tank/internal/websearch"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

type Services struct {
	Gateway  contracts.ModelGateway
	Supply   *supply.Reader
	Sources  *sources.Service
	Receiver *inbox.Receiver
	Handler  *inbox.Handler
	Pipeline *pipeline.Pipeline
	Sessions *session.Service
	Sender   *outbox.Sender
	Timer    *timer.Timer
	Sandbox  contracts.Sandbox

	truth *truth.Service
}

type runningItems struct{ pipeline *pipeline.Pipeline }

func (r *runningItems) Running() int {
	if r.pipeline == nil {
		return 0
	}
	return r.pipeline.Running()
}

func (a *App) CaptureClient() (*captureclient.Client, error) { return captureclient.New(a.Capture) }

func (a *App) opsCards(chats Chats) (*opscard.Cards, *sources.Policy, error) {
	policy, err := sources.NewPolicy(a.Gen)
	if err != nil {
		return nil, nil, err
	}
	cards, err := opscard.New(opscard.Deps{Gen: a.Gen, Clock: a.Clock, Policy: policy, OpsChat: chats.Ops})
	return cards, policy, err
}

func (a *App) Sandbox() (*sandbox.Sandbox, error) {
	return sandbox.New(sandbox.Deps{
		Gen: a.Gen, Clock: a.Clock, Log: a.Log, Name: a.SandboxName,
		DisableBrowser: a.Capabilities.DisableBrowser,
	})
}

func (a *App) Gateway() (*codexgw.Gateway, error) {
	return codexgw.New(codexgw.Deps{Gen: a.Gen, Clock: a.Clock, Log: a.Log, Transport: a.Transport})
}

func (a *App) sensor() (*xsensor.Sensor, error) {
	registry, err := a.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	var accounts []record.Record
	for _, value := range record.List(registry, "x_accounts") {
		if account, ok := value.(record.Record); ok {
			accounts = append(accounts, account)
		}
	}
	settings := a.Gen.Settings()
	return xsensor.New(xsensor.Deps{
		Token: settings.ApifyAPIToken.Reveal(),
		List: xsensor.ListConfig{
			ListID:    settings.XListID,
			QueryID:   settings.XListQueryID,
			AuthToken: settings.XAuthToken.Reveal(),
			CSRFToken: settings.XCSRFToken.Reveal(),
		},
		UserAgent: settings.UserAgent,
		Accounts:  accounts,
		Transport: a.Transport,
	})
}

func (a *App) sources(d sources.Deps) (*sources.Service, error) {
	var err error
	if d.Capture, err = a.CaptureClient(); err != nil {
		return nil, err
	}
	if d.SourceParser, err = sourceparse.New(sourceparse.Deps{}); err != nil {
		return nil, err
	}
	if d.XPosts, err = a.sensor(); err != nil {
		return nil, err
	}
	d.Store, d.Gen, d.Clock, d.Log, d.Transport = a.Store, a.Gen, a.Clock, a.Log, a.Transport
	return sources.New(d)
}

func (a *App) web(capture contracts.Capture, transport http.RoundTripper) (*websearch.Service, *webpage.Fetcher, error) {
	limiter, err := websearch.NewLimiter(a.Clock)
	if err != nil {
		return nil, nil, err
	}
	search, err := websearch.New(websearch.Deps{Gen: a.Gen, Clock: a.Clock, Limiter: limiter, Transport: transport})
	if err != nil {
		return nil, nil, err
	}
	pages, err := webpage.New(webpage.Deps{Gen: a.Gen, Clock: a.Clock, Capture: capture, Transport: transport})
	return search, pages, err
}

func (a *App) Services(ctx context.Context, lost <-chan struct{}) (_ *Services, err error) {
	caps := a.Capabilities
	client := caps.Telegram
	if client == nil {
		if client, err = a.Telegram(); err != nil {
			return nil, err
		}
	}
	var chats Chats
	if a.FixedChats != nil {
		chats = *a.FixedChats
	} else {
		if chats, err = a.Chats(ctx, client); err != nil {
			return nil, err
		}
	}
	s := &Services{}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.Close(context.WithoutCancel(ctx)))
		}
	}()
	capture := caps.Capture
	if capture == nil {
		if capture, err = a.CaptureClient(); err != nil {
			return nil, err
		}
	}
	cards, policy, err := a.opsCards(chats)
	if err != nil {
		return nil, err
	}
	box, err := outbox.New(outbox.Deps{Store: a.Store, Clock: a.Clock})
	if err != nil {
		return nil, err
	}
	items := &runningItems{}
	notices, err := opsnotice.New(opsnotice.Deps{
		Store: a.Store, Gen: a.Gen, Log: a.Log, Outbox: box, ClickHouse: a.ClickHouse, Items: items, OpsChat: chats.Ops,
	})
	if err != nil {
		return nil, err
	}
	letters, err := inbox.New(inbox.Deps{
		Store: a.Store, Gen: a.Gen, Clock: a.Clock, Log: a.Log, Outbox: box, Client: client,
		AlertsChat: chats.Alerts, OpsChat: chats.Ops,
	})
	if err != nil {
		return nil, err
	}
	if caps.Model == nil {
		if caps.ModelGateway != nil {
			s.Gateway = caps.ModelGateway
		} else {
			agentSettings, err := a.Gen.Agent()
			if err != nil {
				return nil, err
			}
			if agentSettings.UsesCodexGateway() {
				gw, err := a.Gateway()
				if err != nil {
					return nil, err
				}
				s.Gateway = gw
			}
		}
	}
	if caps.Sandbox != nil {
		s.Sandbox = caps.Sandbox
	} else {
		box, err := a.Sandbox()
		if err != nil {
			return nil, err
		}
		s.Sandbox = box
	}
	if caps.WrapSandbox != nil && s.Sandbox != nil {
		s.Sandbox = caps.WrapSandbox(s.Sandbox)
	}
	classifier := caps.Classifier
	if classifier == nil {
		if classifier, err = decision1.New(decision1.Deps{Gen: a.Gen, Transport: a.Transport}); err != nil {
			return nil, err
		}
	}
	search, pages := caps.Searcher, caps.PageFetcher
	if search == nil || pages == nil {
		defaultSearch, defaultPages, err := a.web(capture, a.Transport)
		if err != nil {
			return nil, err
		}
		if search == nil {
			search = defaultSearch
		}
		if pages == nil {
			pages = defaultPages
		}
	}
	w := &world{
		gen: a.Gen, store: a.Store, clickhouse: a.ClickHouse, clock: a.Clock, ids: a.IDs, log: a.Log, secrets: a.Secrets,
		lost: lost, chats: chats, capture: capture, classifier: classifier, searcher: search, pages: pages, telegram: client,
		opsCards: cards, notices: notices, outbox: box, answers: letters, files: letters,
		sandbox: s.Sandbox, gateway: s.Gateway, transport: a.Transport, env: a.Environment, model: caps.Model, prompts: caps.Prompts, note: caps.PromptNote,
		extraToolSets: caps.ExtraToolSets, tools: caps.WrapTools,
		steps: func(m *market.Service, sessions *session.Service) []workloop.Step {
			return append(append(m.Steps(), notices.Steps()...), sessions.Steps()...)
		},
	}
	p, err := w.assemble()
	if err != nil {
		return nil, err
	}
	items.pipeline = p.pipeline
	s.Pipeline, s.Sessions, s.Sender, s.Timer, s.truth = p.pipeline, p.sessions, p.sender, p.timer, p.truth
	budgets := ratebudget.New(a.Clock)
	if !caps.DisableSources {
		if s.Sources, err = a.sources(sources.Deps{
			Budgets: budgets, Lost: lost, SourcePolicy: policy, OpsCards: cards, Notices: notices, Wake: s.Pipeline.Wake,
		}); err != nil {
			return nil, err
		}
	}
	if !caps.DisableSupply {
		if s.Supply, err = supply.New(supply.Deps{
			Store: a.Store, Gen: a.Gen, Clock: a.Clock, Log: a.Log, Budgets: budgets, Transport: a.Transport,
		}); err != nil {
			return nil, err
		}
	}
	if s.Handler, err = inbox.NewHandler(inbox.HandlerDeps{Inbox: letters, Sessions: s.Sessions, Lost: lost}); err != nil {
		return nil, err
	}
	if !caps.DisableTelegramPolling {
		s.Receiver, err = inbox.NewReceiver(inbox.ReceiverDeps{Inbox: letters, TokenSheets: p.sheets, Stored: s.Handler.Wake})
	}
	return s, err
}

func (s *Services) Close(ctx context.Context) error {
	if s.truth != nil {
		s.truth.Close()
	}
	if s.Sandbox != nil {
		return s.Sandbox.Close(ctx)
	}
	return nil
}
