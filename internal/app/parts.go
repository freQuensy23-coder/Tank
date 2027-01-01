package app

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/agent/loop"
	"github.com/freQuensy23-coder/Tank/internal/agent/prompt"
	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/decide"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/read"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/web"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
	"github.com/freQuensy23-coder/Tank/internal/truth"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type world struct {
	gen        *config.Generation
	agentCfg   *config.AgentSettings
	store      *store.Store
	clickhouse *clickhouse.Client
	clock      clock.Clock
	ids        clock.IDGen
	log        *slog.Logger
	secrets    *redact.Set
	lost       <-chan struct{}
	chats      Chats

	capture    contracts.Capture
	classifier contracts.Classifier
	searcher   contracts.Searcher
	pages      contracts.PageFetcher
	telegram   contracts.TelegramClient
	opsCards   contracts.OpsCards
	notices    contracts.Notices
	outbox     *outbox.Outbox
	answers    contracts.Answers
	files      contracts.Files

	sandbox       contracts.Sandbox
	gateway       contracts.ModelGateway
	transport     http.RoundTripper
	env           config.Source
	model         loop.Model
	prompts       contracts.Prompts
	note          string
	extraToolSets []contracts.ToolSet
	tools         func(contracts.ToolSet) contracts.ToolSet
	steps         func(*market.Service, *session.Service) []workloop.Step
}

type parts struct {
	market     *market.Service
	truth      *truth.Service
	sheets     *tokensheet.Service
	sessions   *session.Service
	dispatcher *eventtools.Dispatcher
	pipeline   *pipeline.Pipeline
	sender     *outbox.Sender
	timer      *timer.Timer
}

func (w *world) assemble() (_ *parts, err error) {
	p := &parts{}
	defer func() {
		if err != nil && p.truth != nil {
			p.truth.Close()
		}
	}()
	names, err := identity.New(identity.Deps{Gen: w.gen})
	if err != nil {
		return nil, err
	}
	contract, err := toolargs.New(toolargs.Deps{Gen: w.gen, Identity: names})
	if err != nil {
		return nil, err
	}
	if p.market, err = market.New(market.Deps{
		Store: w.store, ClickHouse: w.clickhouse, Gen: w.gen, Clock: w.clock, Log: w.log, Capture: w.capture,
	}); err != nil {
		return nil, err
	}
	if p.truth, err = truth.New(truth.Deps{
		Store: w.store, ClickHouse: w.clickhouse, Gen: w.gen, Clock: w.clock, IDs: w.ids, Log: w.log, Lost: w.lost, Market: p.market,
	}); err != nil {
		return nil, err
	}
	if p.sheets, err = tokensheet.New(tokensheet.Deps{
		Store: w.store, Gen: w.gen, Clock: w.clock, Outbox: w.outbox, OpsChat: w.chats.Ops,
	}); err != nil {
		return nil, err
	}
	reads, err := read.New(read.Deps{Gen: w.gen, Clock: w.clock, Identity: names, Market: w.clickhouse})
	if err != nil {
		return nil, err
	}
	brief, err := w.brief(reads, p.truth)
	if err != nil {
		return nil, err
	}
	agent := session.Deps{
		Store: w.store, Gen: w.gen, Agent: w.agentCfg, Clock: w.clock, IDs: w.ids, Log: w.log, Lost: w.lost, TokenSheets: p.sheets,
		Answers: w.answers, Files: w.files, OpsCards: w.opsCards, Notices: w.notices,
	}
	turns, err := w.agent(&agent, contract, brief)
	if err != nil {
		return nil, err
	}
	if p.sessions, err = session.New(agent); err != nil {
		return nil, err
	}
	if p.dispatcher, err = w.dispatcher(p, reads, contract); err != nil {
		return nil, err
	}
	if turns != nil {
		turns.SetDispatcher(p.dispatcher)
	}
	if p.pipeline, err = pipeline.New(pipeline.Deps{
		Store: w.store, Gen: w.gen, Clock: w.clock, IDs: w.ids, Log: w.log, Lost: w.lost, Classifier: w.classifier,
		Sessions: p.sessions, OpsCards: w.opsCards,
	}); err != nil {
		return nil, err
	}
	if p.sender, err = outbox.NewSender(outbox.SenderDeps{
		Store: w.store, Clock: w.clock, Log: w.log, Lost: w.lost, Outbox: w.outbox, Client: w.telegram,
		OpsCards: w.opsCards, Notices: w.notices, TokenSheets: p.sheets,
	}); err != nil {
		return nil, err
	}
	var steps []workloop.Step
	if w.steps != nil {
		steps = w.steps(p.market, p.sessions)
	}
	p.timer, err = timer.New(timer.Deps{
		Store: w.store, Gen: w.gen, Clock: w.clock, Log: w.log, Sessions: p.sessions, Steps: steps,
		Moves: read.NewMoves(reads, p.truth),
	})
	return p, err
}

func (w *world) brief(reads *read.Set, prices *truth.Service) (*read.Briefs, error) {
	subjects, err := pipeline.NewViews(w.gen)
	if err != nil {
		return nil, err
	}
	return read.NewBriefs(read.BriefDeps{Set: reads, Subjects: subjects, Prices: prices, Log: w.log})
}

func (w *world) agent(d *session.Deps, contract *toolargs.Contract, brief *read.Briefs) (*loop.Runner, error) {
	if w.sandbox == nil {
		return nil, nil
	}
	prompts := w.prompts
	if prompts == nil {
		var err error
		prompts, err = prompt.New(prompt.Deps{Gen: w.gen, Agent: w.agentCfg, ToolContract: contract, Sandbox: w.sandbox, Brief: brief, Note: w.note})
		if err != nil {
			return nil, err
		}
	}
	model := w.model
	if model == nil {
		var agentSettings config.AgentSettings
		if w.agentCfg != nil {
			agentSettings = *w.agentCfg
		} else {
			var err error
			agentSettings, err = w.gen.Agent()
			if err != nil {
				return nil, err
			}
		}
		var rt http.RoundTripper
		var apiKey string
		if w.gateway != nil {
			rt = w.gateway.RoundTripper()
		} else {
			rt = w.transport
			var err error
			apiKey, err = agentSettings.ResolveAPIKey(w.env)
			if err != nil {
				return nil, err
			}
			if apiKey != "" && w.secrets != nil {
				w.secrets.Add(apiKey)
			}
		}
		var err error
		model, err = llm.New(context.Background(), llm.Deps{
			Config: llm.Config{
				Model:             agentSettings.ModelID,
				Protocol:          agentSettings.Protocol,
				BaseURL:           agentSettings.BaseURL,
				APIKey:            apiKey,
				ReasoningEffort:   agentSettings.ReasoningEffort,
				SessionHeader:     agentSettings.SessionHeader,
				Headers:           agentSettings.Headers,
				MaxOutputTokens:   agentSettings.MaxOutputTokens,
				PreserveReasoning: agentSettings.PreserveReasoning,
				Replay:            w.gen.Settings().Replay,
			},
			Transport: rt,
			Clock:     w.clock,
			Log:       w.log,
		})
		if err != nil {
			return nil, err
		}
	}
	turns, err := loop.New(loop.Deps{
		Store: w.store, Gen: w.gen, Agent: w.agentCfg, Clock: w.clock, Log: w.log, Secrets: w.secrets, Model: model, Builtins: w.sandbox.Builtins(),
	})
	if err != nil {
		return nil, err
	}
	d.Prompts, d.TurnRunner, d.Sandbox = prompts, turns, w.sandbox
	return turns, nil
}

func (w *world) dispatcher(
	p *parts, reads *read.Set, contract *toolargs.Contract,
) (*eventtools.Dispatcher, error) {
	pages, err := web.New(web.Deps{Gen: w.gen, Clock: w.clock, Searcher: w.searcher, PageFetcher: w.pages, Log: w.log})
	if err != nil {
		return nil, err
	}
	decided, err := decide.New(decide.Deps{
		Store: w.store, Clock: w.clock, IDs: w.ids, Outbox: w.outbox, Sessions: p.sessions, OpsCards: w.opsCards,
		Notices: w.notices, AlertChat: w.chats.Alerts, Build: w.gen.CodeVersion(),
	})
	if err != nil {
		return nil, err
	}
	computed, err := compute.New(compute.Deps{
		Store: w.store, Gen: w.gen, Clock: w.clock, IDs: w.ids, Market: p.market, Truth: p.truth,
		Folders: p.sessions, Projection: contract,
	})
	if err != nil {
		return nil, err
	}
	planned, err := plan.New(plan.Deps{Gen: w.gen, Clock: w.clock, IDs: w.ids, TokenSheets: p.sheets})
	if err != nil {
		return nil, err
	}
	sets := append([]contracts.ToolSet{reads, pages, computed, planned, decided, p.sessions}, w.extraToolSets...)
	if w.tools != nil {
		for i, set := range sets {
			sets[i] = w.tools(set)
		}
	}
	made, err := eventtools.New(eventtools.Deps{Store: w.store, Contract: contract, Sets: sets, Secrets: w.secrets, Log: w.log})
	if err != nil {
		return nil, err
	}
	schemas, err := contract.Schemas()
	if err != nil {
		return nil, err
	}
	for _, schema := range schemas {
		if !made.Has(schema.Name) {
			return nil, fault.Config("No tool set answers the tool %s of the contract", schema.Name)
		}
	}
	return made, nil
}
