package compare

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	tickTool    = "@tick"
	itemTool    = "@item"
	sessionTool = "@session"

	noTransport = "The comparison has no Telegram transport for this call"
	deliverWait = 5 * time.Millisecond
	deliverMost = 4000
)

type Deps struct {
	Gen         *config.Generation
	DatabaseURL string
	ClickHouse  *clickhouse.Client
	Log         *slog.Logger
	Deadline    time.Duration
	Evaluations []byte
}

func Play(ctx context.Context, raw []byte, d Deps) (*Document, error) {
	c, err := replay.Load(raw)
	if err != nil {
		return nil, err
	}
	pages, err := pagesOf(raw)
	if err != nil {
		return nil, err
	}
	p := &player{document: NewDocument(), wait: clock.System{}, pages: pages, sessions: map[string]string{},
		owners: map[string]string{}, latest: map[string]string{}}
	report, err := replay.Run(ctx, c, replay.CapturedTools, replay.Deps{
		Gen: d.Gen, DatabaseURL: d.DatabaseURL, ClickHouse: d.ClickHouse, Build: p.build, Log: d.Log, Deadline: d.Deadline,
	})
	if err != nil {
		return nil, err
	}
	if p.failure != nil {
		return nil, p.failure
	}
	if report.Status != replay.Completed {
		return nil, fault.Value("The case %s did not complete: %s", c.ID(), record.PyStr(report.Failure["reason"]))
	}
	return p.document, evaluate(p.document, d.Gen, d.Evaluations)
}

type player struct {
	engines  *engines
	document *Document
	wait     clock.Clock
	calls    int
	failure  error
	pages    web
	sessions map[string]string
	session  string
	owners   map[string]string
	latest   map[string]string

	messenger messenger
}

func (p *player) build(ctx context.Context, w *replay.World) (*replay.Services, error) {
	e, err := assemble(ctx, w, p.pages)
	if err != nil {
		return nil, err
	}
	p.engines = e
	return &replay.Services{
		Dispatcher: p, TokenSheets: e.sheets, SourcePolicy: e.policy, SourceParser: e.parser, Sessions: e.sessions,
		Timer: e.timer, Close: p.close,
	}, nil
}

func (p *player) close(ctx context.Context, _ []string) error {
	defer p.engines.truth.Close()
	if err := p.collect(ctx); err != nil && p.failure == nil {
		p.failure = err
	}
	return nil
}

func (p *player) Has(tool string) bool {
	return tool == tickTool || tool == itemTool || tool == sessionTool || p.engines.tools.Has(tool)
}

func (p *player) Dispatch(
	ctx context.Context, call contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	call, write = p.addressed(call, write)
	switch call.Tool {
	case sessionTool:
		return contracts.ToolResult{Status: rows.ToolOK, Text: "null"}, p.remember(p.change(ctx, call))
	case tickTool:
		return contracts.ToolResult{Status: rows.ToolOK, Text: "null"}, p.remember(p.tick(ctx))
	case itemTool:
		return contracts.ToolResult{Status: rows.ToolOK, Text: "null"}, p.remember(p.give(ctx, call))
	}
	answer, err := p.engines.tools.Dispatch(ctx, call, write)
	if err != nil {
		return answer, p.remember(err)
	}
	p.calls++
	return answer, p.remember(p.document.Add(ToolResults, record.Record{
		"n": p.calls, "tool": call.Tool, "status": string(answer.Status), "result": shown(answer.Text),
	}))
}

func shown(text string) any {
	value, err := record.Decode([]byte(text))
	if err != nil {
		return text
	}
	return value
}

func (p *player) remember(err error) error {
	if p.failure == nil {
		p.failure = err
	}
	return err
}

func (p *player) give(ctx context.Context, call contracts.ToolCall) error {
	var arguments struct {
		ItemID string `json:"item_id"`
	}
	if err := json.Unmarshal(call.Raw, &arguments); err != nil {
		return err
	}
	p.owners[arguments.ItemID], p.latest[p.session] = p.session, arguments.ItemID
	return p.engines.world.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := newsdb.GiveToAgent(ctx, tx, arguments.ItemID, call.SessionID, rows.Route{Decision: "NEW"}); err != nil {
			return err
		}
		return p.received(ctx, tx, call.SessionID, arguments.ItemID)
	})
}

func (p *player) tick(ctx context.Context) error {
	if err := p.engines.timer.Tick(ctx, p.engines.world.Clock.Now()); err != nil {
		return err
	}
	return p.deliver(ctx)
}

func (p *player) due(ctx context.Context) (bool, error) {
	w := p.engines.world
	row, err := telegramdb.Due(ctx, w.Store, telegramdb.LaneCards, w.Clock.Now())
	return row != nil, err
}

func (p *player) deliver(ctx context.Context) error {
	due, err := p.due(ctx)
	if err != nil || !due {
		return err
	}
	sender, err := p.engines.sender(&p.messenger)
	if err != nil {
		return err
	}
	running, stop := context.WithCancel(ctx)
	defer stop()
	var group sync.WaitGroup
	var failure error
	group.Go(func() { failure = sender.Run(running) })
	for range deliverMost {
		if due, err = p.due(ctx); err != nil || !due {
			break
		}
		if err = p.wait.Sleep(ctx, deliverWait); err != nil {
			break
		}
	}
	drained := sender.Drain(ctx)
	stop()
	group.Wait()
	switch {
	case err != nil:
		return err
	case due:
		return fault.Value("A due card was not sent")
	case drained != nil:
		return drained
	}
	return failure
}
