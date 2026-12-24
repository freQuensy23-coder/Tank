package compare

import (
	"context"
	"log/slog"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/card"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/read"
	webtools "github.com/freQuensy23-coder/Tank/internal/eventtools/web"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/write"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
	"github.com/freQuensy23-coder/Tank/internal/truth"
	"github.com/freQuensy23-coder/Tank/internal/webpage"
)

const (
	alertsChat = -1001
	opsChat    = -1002
)

type engines struct {
	world    *replay.World
	pages    web
	log      *slog.Logger
	names    *identity.Registry
	contract *toolargs.Contract
	outbox   *outbox.Outbox
	sheets   *tokensheet.Service
	market   *market.Service
	truth    *truth.Service
	sessions *session.Service
	rules    *decision.Engine
	policy   *sources.Policy
	parser   *sourceparse.Parser
	cards    *opscard.Cards
	timer    *timer.Timer
	tools    *eventtools.Dispatcher
}

func assemble(_ context.Context, w *replay.World, pages web) (*engines, error) {
	e := &engines{world: w, log: w.Log, pages: pages}
	for _, make := range []func() error{e.base, e.analysis, e.agent, e.news, e.dispatcher} {
		if err := make(); err != nil {
			if e.truth != nil {
				e.truth.Close()
			}
			return nil, err
		}
	}
	return e, nil
}

func (e *engines) base() (err error) {
	w := e.world
	if e.names, err = identity.New(identity.Deps{Gen: w.Gen}); err != nil {
		return err
	}
	if e.contract, err = toolargs.New(toolargs.Deps{Gen: w.Gen, Identity: e.names}); err != nil {
		return err
	}
	if e.outbox, err = outbox.New(outbox.Deps{Store: w.Store, Clock: w.Clock}); err != nil {
		return err
	}
	e.sheets, err = tokensheet.New(tokensheet.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, Outbox: e.outbox, OpsChat: opsChat,
	})
	return err
}

func (e *engines) analysis() (err error) {
	w := e.world
	if e.market, err = market.New(market.Deps{
		Store: w.Store, ClickHouse: w.ClickHouse, Gen: w.Gen, Clock: w.Clock, Log: e.log, Capture: w.Capture,
	}); err != nil {
		return err
	}
	if e.rules, err = decision.New(decision.Deps{Generation: w.Gen, IDs: w.IDs}); err != nil {
		return err
	}
	e.truth, err = truth.New(truth.Deps{
		Store: w.Store, ClickHouse: w.ClickHouse, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: e.log,
		Market: &filled{Market: e.market, store: w.Store, clock: w.Clock},
	})
	return err
}

func (e *engines) agent() (err error) {
	w := e.world
	if e.sessions, err = session.New(session.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: e.log, TokenSheets: e.sheets, OpsCards: w.OpsCards,
		Notices: w.Notices,
	}); err != nil {
		return err
	}
	e.timer, err = timer.New(timer.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, Log: e.log, Truth: e.truth, Sessions: e.sessions,
	})
	return err
}

func (e *engines) news() (err error) {
	w := e.world
	if e.policy, err = sources.NewPolicy(w.Gen); err != nil {
		return err
	}
	if e.parser, err = sourceparse.New(sourceparse.Deps{}); err != nil {
		return err
	}
	e.cards, err = opscard.New(opscard.Deps{Gen: w.Gen, Clock: w.Clock, Policy: e.policy, OpsChat: opsChat})
	return err
}

func (e *engines) dispatcher() error {
	w := e.world
	reads, err := read.New(read.Deps{Gen: w.Gen, Clock: w.Clock, Identity: e.names, Market: w.ClickHouse})
	if err != nil {
		return err
	}
	fetcher, err := webpage.New(webpage.Deps{Gen: w.Gen, Clock: w.Clock, Capture: w.Capture, Transport: e.pages})
	if err != nil {
		return err
	}
	pages, err := webtools.New(webtools.Deps{
		Gen: w.Gen, Clock: w.Clock, Searcher: w.Searcher, PageFetcher: fetcher, Log: e.log,
	})
	if err != nil {
		return err
	}
	writes, err := write.New(write.Deps{
		Gen: w.Gen, Identity: e.names, Sessions: e.sessions, OpsCards: w.OpsCards, Clock: w.Clock, IDs: w.IDs,
	})
	if err != nil {
		return err
	}
	computed, err := compute.New(compute.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Market: e.market, Truth: e.truth, Engine: e.rules,
		OpsCards: w.OpsCards, Folders: e.sessions, Projection: e.contract,
	})
	if err != nil {
		return err
	}
	published, err := publish.New(publish.Deps{
		Gen: w.Gen, Clock: w.Clock, Cards: card.New(), Outbox: e.outbox, OpsCards: w.OpsCards, AlertsChat: alertsChat,
		Log: e.log,
	})
	if err != nil {
		return err
	}
	planned, err := plan.New(plan.Deps{Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, TokenSheets: e.sheets})
	if err != nil {
		return err
	}
	var sets []contracts.ToolSet
	for _, set := range []contracts.ToolSet{reads, writes, computed, published, planned} {
		sets = append(sets, w.Tools(set))
	}
	sets = append(sets, pages)
	e.tools, err = eventtools.New(eventtools.Deps{
		Store: w.Store, Contract: e.contract, Sets: sets, Secrets: redact.NewSet(), Log: e.log,
	})
	return err
}

func (e *engines) sender(client contracts.TelegramClient) (*outbox.Sender, error) {
	w := e.world
	return outbox.NewSender(outbox.SenderDeps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: e.log, Outbox: e.outbox, Client: client,
		OpsCards: w.OpsCards, Notices: w.Notices, TokenSheets: e.sheets,
	})
}
