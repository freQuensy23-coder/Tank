//go:build integration

package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/card"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
	readset "github.com/freQuensy23-coder/Tank/internal/eventtools/read"
	webset "github.com/freQuensy23-coder/Tank/internal/eventtools/web"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/write"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
	"github.com/freQuensy23-coder/Tank/internal/truth"
)

const uniswap = "uniswap:UNI"

type ask func(tool string, args record.Record) record.Record

type stage struct {
	t      *testing.T
	gen    *config.Generation
	url    string
	market *clickhouse.Client
	think  func(ctx context.Context, turn contracts.Turn, ask ask) error
	before func(w *World)

	mu       sync.Mutex
	world    *World
	turns    []contracts.Turn
	closed   []string
	sessions SessionsPort
	database string
}

func newStage(t *testing.T) *stage {
	t.Helper()
	return &stage{
		t: t, gen: testkit.Generation(t), url: testkit.PostgresURL(t), market: testkit.ClickHouse(t),
		think: func(context.Context, contracts.Turn, ask) error { return nil },
	}
}

func (s *stage) run(c *Case, mode Mode) (*Report, error) {
	s.t.Helper()
	return Run(testkit.Context(s.t), c, mode, Deps{
		Gen: s.gen, DatabaseURL: s.url, ClickHouse: s.market, Build: s.build, Deadline: 60 * time.Second,
		Log: slog.New(slog.NewTextHandler(s.t.Output(), nil)),
	})
}

func (s *stage) finished(c *Case, mode Mode) *Report {
	s.t.Helper()
	report, err := s.run(c, mode)
	must(s.t, err)
	if report.Status != Completed {
		s.t.Fatalf("%s %v %v", report.Status, report.Failure, report.Divergence)
	}
	return report
}

func (s *stage) build(ctx context.Context, w *World) (*Services, error) {
	s.mu.Lock()
	s.world, s.database = w, w.ClickHouse.Database()
	s.mu.Unlock()
	quiet := slog.New(slog.DiscardHandler)
	box, err := outbox.New(outbox.Deps{Store: w.Store, Clock: w.Clock})
	if err != nil {
		return nil, err
	}
	sheets, err := tokensheet.New(tokensheet.Deps{Store: w.Store, Gen: w.Gen, Clock: w.Clock, Outbox: box, OpsChat: -2})
	if err != nil {
		return nil, err
	}
	prices, err := market.New(market.Deps{
		Store: w.Store, ClickHouse: w.ClickHouse, Gen: w.Gen, Clock: w.Clock, Log: quiet, Capture: w.Capture,
	})
	if err != nil {
		return nil, err
	}
	engine, err := truth.New(truth.Deps{
		Store: w.Store, ClickHouse: w.ClickHouse, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: quiet, Market: prices,
	})
	if err != nil {
		return nil, err
	}
	agent := &scripted{stage: s, world: w}
	sessions, err := session.New(session.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: quiet, Prompts: prompts{}, TurnRunner: agent,
		Sandbox: sandbox{}, TokenSheets: sheets, OpsCards: w.OpsCards, Notices: w.Notices,
	})
	if err != nil {
		return nil, err
	}
	names, err := identity.New(identity.Deps{Gen: w.Gen})
	if err != nil {
		return nil, err
	}
	contract, err := toolargs.New(toolargs.Deps{Gen: w.Gen, Identity: names})
	if err != nil {
		return nil, err
	}
	rules, err := decision.New(decision.Deps{Generation: w.Gen, IDs: w.IDs})
	if err != nil {
		return nil, err
	}
	reads, err := readset.New(readset.Deps{Gen: w.Gen, Clock: w.Clock, Identity: names, Market: w.ClickHouse})
	if err != nil {
		return nil, err
	}
	pages, err := webset.New(webset.Deps{
		Gen: w.Gen, Clock: w.Clock, Searcher: w.Searcher, PageFetcher: w.PageFetcher, Log: quiet,
	})
	if err != nil {
		return nil, err
	}
	writes, err := write.New(write.Deps{
		Gen: w.Gen, Identity: names, Sessions: sessions, OpsCards: w.OpsCards, Clock: w.Clock, IDs: w.IDs,
	})
	if err != nil {
		return nil, err
	}
	calculated, err := compute.New(compute.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Market: prices, Truth: engine, Engine: rules,
		OpsCards: w.OpsCards, Folders: sessions, Projection: contract,
	})
	if err != nil {
		return nil, err
	}
	published, err := publish.New(publish.Deps{
		Gen: w.Gen, Clock: w.Clock, Cards: card.New(), Outbox: box, OpsCards: w.OpsCards, AlertsChat: -1, Log: quiet,
	})
	if err != nil {
		return nil, err
	}
	planned, err := plan.New(plan.Deps{Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, TokenSheets: sheets})
	if err != nil {
		return nil, err
	}
	tools, err := eventtools.New(eventtools.Deps{
		Store: w.Store, Contract: contract, Secrets: &redact.Set{}, Log: quiet,
		Sets: []contracts.ToolSet{
			w.Tools(reads), w.Tools(pages), w.Tools(writes), w.Tools(calculated), w.Tools(published), w.Tools(planned),
		},
	})
	if err != nil {
		return nil, err
	}
	agent.tools = tools
	router, err := pipeline.New(pipeline.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, Log: quiet, Classifier: w.Classifier, Sessions: sessions,
		OpsCards: w.OpsCards,
	})
	if err != nil {
		return nil, err
	}
	ticks, err := timer.New(timer.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, Log: quiet, Truth: engine, Sessions: sessions,
	})
	if err != nil {
		return nil, err
	}
	sender, err := outbox.NewSender(outbox.SenderDeps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Log: quiet, Outbox: box, Client: w.Telegram,
		OpsCards: w.OpsCards, Notices: w.Notices, TokenSheets: sheets,
	})
	if err != nil {
		return nil, err
	}
	policy, err := sources.NewPolicy(w.Gen)
	if err != nil {
		return nil, err
	}
	parser, err := sourceparse.New(sourceparse.Deps{})
	if err != nil {
		return nil, err
	}
	return &Services{
		Dispatcher: tools, TokenSheets: sheets, SourcePolicy: policy, SourceParser: parser, Sessions: sessions,
		Pipeline: router, Timer: ticks, Sender: sender,
		Close: func(_ context.Context, sessionIDs []string) error {
			if s.before != nil {
				s.before(w)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			s.closed, s.sessions = sessionIDs, sessions
			engine.Close()
			return nil
		},
	}, nil
}

type scripted struct {
	stage *stage
	world *World
	tools *eventtools.Dispatcher

	mu    sync.Mutex
	calls int
}

func (a *scripted) Run(ctx context.Context, turn contracts.Turn) (string, error) {
	a.stage.mu.Lock()
	a.stage.turns = append(a.stage.turns, turn)
	a.stage.mu.Unlock()
	var failure error
	err := a.stage.think(ctx, turn, func(tool string, args record.Record) record.Record {
		if failure != nil {
			return nil
		}
		var shown record.Record
		shown, failure = a.ask(ctx, turn, tool, args)
		return shown
	})
	if err == nil {
		err = failure
	}
	return "done", err
}

func (a *scripted) ask(ctx context.Context, turn contracts.Turn, tool string, args record.Record) (record.Record, error) {
	raw, err := record.Canonical(args)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.calls++
	call := contracts.ToolCall{
		Tool: tool, SessionID: turn.Session.SessionID, ItemID: turn.ItemID, Trigger: turn.Kind,
		CallID: fmt.Sprintf("call-%d", a.calls), CalledAt: a.world.Clock.Now(), Raw: json.RawMessage(raw),
	}
	a.mu.Unlock()
	answer, err := a.tools.Dispatch(ctx, call, func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		return appendResult(ctx, tx, call, r, a.world.Clock.Now())
	})
	if err != nil {
		return nil, err
	}
	shown, _ := result.Shown(answer.Text).(record.Record)
	return record.Record{"status": string(answer.Status), "reason": answer.Reason, "result": shown}, nil
}

type prompts struct{}

func (prompts) Build(context.Context) (contracts.PromptBundle, error) {
	return contracts.PromptBundle{System: "system", Version: "prompt"}, nil
}

func (prompts) Message(
	_ context.Context, _ store.Querier, _ rows.Session, kind contracts.InputKind, payload json.RawMessage,
) (string, error) {
	return string(kind) + " " + string(payload), nil
}

type box struct{ contracts.Box }

func (box) Replaced() bool                     { return false }
func (box) Spec() string                       { return "spec" }
func (box) CloseBrowser(context.Context) error { return nil }

type sandbox struct{ contracts.Sandbox }

func (sandbox) Ready(context.Context) error { return nil }

func (sandbox) Open(context.Context, string, contracts.SessionFiles) (contracts.Box, error) {
	return box{}, nil
}

func (sandbox) Remove(context.Context, string) error { return nil }

func object(text string, changes ...string) record.Record {
	out, err := record.DecodeRecord([]byte(text))
	if err != nil {
		panic(err)
	}
	for _, change := range changes {
		more, err := record.DecodeRecord([]byte("{" + change + "}"))
		if err != nil {
			panic(err)
		}
		for key, value := range more {
			out[key] = value
		}
	}
	return out
}

func extraction(changes ...string) record.Record {
	return object(`{"is_event": true, "statement": "Uniswap launches a fee switch", "certainty": "LOW",
"certainty_reason": "Integration is not confirmed", "entities": [], "token_ids": ["uniswap:UNI"], "freshness": "FRESH",
"next_milestone": null, "event_time": {"value": null, "precision": "UNKNOWN", "quote": null},
"public_at": {"value": "2020-03-01T11:59:00Z", "precision": "EXACT", "quote": null, "basis": "Company post"},
"checked_sources": ["https://example.org/a"], "claims": [{"type": "FACT", "state_claim": null, "quote": "It launches.",
"subject": "Uniswap", "predicate": "launches", "object": "fee switch", "directionality": "BOTH",
"evidence_class": "PRIMARY_FACT", "verified": true}]}`, changes...)
}

func assessment(class string) record.Record {
	dims := []string{}
	for _, name := range []string{
		"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise",
		"implementation",
	} {
		dims = append(dims, `"`+name+`": {"value": null, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []}`)
	}
	return object(`{"assessment": {"class": "` + class + `", "dims": {` + strings.Join(dims, ", ") + `},
"class_reasons": ["New flow"], "impact_horizon": {"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": [],
"time_to_materiality": "Unknown", "timing_confidence": "LOW"}}}`)
}

func early() record.Record {
	return record.Record{
		"kind": "PRELIMINARY", "what": "Uniswap launches a fee switch.", "verdict": "The launch is announced",
		"why": []any{"Fees rise"}, "unconfirmed": "The counterparty has not confirmed adoption.",
	}
}

func review() record.Record {
	return record.Record{
		"action": "ARM", "review_at": "2020-03-01T12:10:00Z", "review_question": "Is it confirmed?", "expires_in_hours": 24,
	}
}

func (s *stage) list(w *World, sql string) string {
	s.t.Helper()
	found, err := store.Collect[string](context.WithoutCancel(s.t.Context()), w.Store, sql, nil)
	if err != nil {
		s.t.Error(err)
	}
	return strings.Join(found, " | ")
}

func (s *stage) absent(database string) {
	s.t.Helper()
	left, err := s.market.Rows(testkit.Context(s.t), "SELECT name FROM system.databases WHERE name = {name:String}",
		clickhouse.Params{"name": database})
	must(s.t, err)
	if len(left) != 0 || !strings.HasPrefix(database, marketPrefix) {
		s.t.Fatalf("the ClickHouse database %q is left behind", database)
	}
}

func (s *stage) kinds() string {
	var kinds []string
	for _, turn := range s.turns {
		kinds = append(kinds, string(turn.Kind))
	}
	return strings.Join(kinds, " ")
}
