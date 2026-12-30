package truth

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/statements"
)

const (
	captureWait    = 15 * time.Second
	repairBudget   = 45 * time.Second
	repairLookback = 24 * time.Hour
	contextRule    = "normal_range"
	notRequested   = "NOT_REQUESTED"
	notScheduled   = "Required durable event capture was not scheduled"

	databaseTime = `SELECT clock_timestamp()`
)

type Deps struct {
	Store      *store.Store
	ClickHouse *clickhouse.Client
	Gen        *config.Generation
	Clock      clock.Clock
	IDs        clock.IDGen
	Log        *slog.Logger
	Lost       <-chan struct{}
	Market     contracts.Market
}

type Service struct {
	store  *store.Store
	clock  clock.Clock
	ids    clock.IDGen
	market contracts.Market
	reader *statements.Reader
	params model.Params
	rule   any
	build  string
	replay bool
	runner *runner
}

var _ contracts.Truth = (*Service)(nil)

func New(d Deps) (*Service, error) {
	if d.Store == nil || d.ClickHouse == nil || d.Gen == nil || d.Clock == nil || d.IDs == nil || d.Log == nil || d.Market == nil {
		return nil, errors.New("truth: the store, ClickHouse, the configuration, the clock, the identifiers, the log and the market are required")
	}
	thresholds := d.Gen.Thresholds()
	params, err := model.NewParams(thresholds)
	if err != nil {
		return nil, err
	}
	s := &Service{
		store: d.Store, clock: d.Clock, ids: d.IDs, market: d.Market, params: params, build: d.Gen.CodeVersion(),
		reader: statements.New(statements.Deps{ClickHouse: d.ClickHouse, Postgres: d.Store}),
		rule:   contextRule, replay: d.Gen.Settings().Replay,
	}
	if rule, given := thresholds["market_context_rule"]; given {
		s.rule = rule
	}
	s.runner = newRunner(s.assess, d.Clock, d.Log.With(redact.LoggerKey, "tank.analysis.truth"))
	s.runner.lost = d.Lost
	return s, nil
}

func (s *Service) Close() { s.runner.close() }

func (s *Service) Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	anchor, err := s.anchor(ctx, eventID, tokenID)
	if err != nil {
		return nil, err
	}
	return s.runner.compute(ctx, request{eventID, tokenID, cutoff.UTC(), anchor})
}

func (s *Service) anchor(ctx context.Context, eventID, tokenID string) (contracts.Anchor, error) {
	event, err := eventsdb.Get(ctx, s.store, eventID)
	if err != nil {
		return contracts.Anchor{}, err
	}
	if event == nil {
		return contracts.Anchor{}, fault.Value("Market truth event does not exist")
	}
	order, err := capturedb.Target(ctx, s.store, eventID, tokenID)
	if err != nil {
		return contracts.Anchor{}, err
	}
	if order == nil {
		return contracts.Anchor{}, fault.Runtime(notScheduled)
	}
	if order.Anchor.Equal(event.KnownAt) {
		return contracts.Anchor{At: order.Anchor.UTC(), Kind: model.KnownAt}, nil
	}
	return contracts.Anchor{At: order.Anchor.UTC(), Kind: model.PublicAt, Exact: true}, nil
}

func (s *Service) assess(ctx context.Context, r request) (*rows.Analysis, error) {
	waited, err := s.market.Wait(ctx, r.eventID, r.tokenID, r.anchor.At, captureWait)
	if err != nil {
		return nil, err
	}
	if waited["status"] == notRequested {
		return nil, fault.Runtime(notScheduled)
	}
	from := r.cutoff
	if r.anchor.At.Before(from) {
		from = r.anchor.At
	}
	if err := s.market.Repair(ctx, r.tokenID, from.Add(-repairLookback), r.cutoff, repairBudget); err != nil {
		return nil, err
	}
	began, err := s.now(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := s.market.Snapshot(ctx, r.eventID, r.tokenID, contracts.Moment{Cutoff: r.cutoff, Assembled: began}, &r.anchor)
	if err != nil {
		return nil, err
	}
	snapshot["event_id"] = r.eventID
	if r.anchor.Kind == model.PublicAt {
		timeprec.ExactAt(r.anchor.At).Into(snapshot, "event_public_at")
	}
	truth, err := s.measure(ctx, snapshot)
	if err != nil {
		return nil, err
	}
	analysis := rows.Analysis{
		AnalysisID: s.ids.NewID("MTA"), EventID: r.eventID, TokenID: r.tokenID, Cutoff: r.cutoff, CreatedAt: began,
		MoveClass: textOf(truth, "move_class"), DataConfidence: textOf(record.Map(truth, "data_confidence"), "class"), Truth: truth, Build: s.build,
	}
	var stored *rows.Analysis
	err = s.store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		if err := eventsdb.AddAnalysis(ctx, tx, analysis); err != nil {
			return err
		}
		stored, err = eventsdb.Analysis(ctx, tx, analysis.AnalysisID)
		return err
	})
	return stored, err
}

func (s *Service) now(ctx context.Context) (time.Time, error) {
	if s.replay {
		return s.clock.Now(), nil
	}
	now, _, err := store.One[time.Time](ctx, s.store, databaseTime, nil)
	return now.UTC(), err
}

func textOf(document record.Record, field string) *string {
	if text, ok := document[field].(string); ok {
		return &text
	}
	return nil
}

func undirected(relative record.Record) {
	if _, measured := relative["repricing_sign"]; measured && relative["expected_direction"] == nil {
		relative["repricing_sign"], relative["repricing_band"] = nil, nil
	}
}

func (s *Service) measure(ctx context.Context, snapshot record.Record) (record.Record, error) {
	if s.rule != contextRule {
		return nil, fault.Value("Only the approved §5.7 normal_range market context rule is supported")
	}
	in, query, usable, err := s.input(snapshot)
	if err != nil {
		return nil, err
	}
	if usable {
		if in.Evidence, err = s.reader.Gather(ctx, query); err != nil {
			return nil, err
		}
	}
	measured, err := document(in)
	undirected(record.Map(measured, "relative"))
	return measured, err
}

func (s *Service) input(raw record.Record) (in flow.Input, query statements.Request, usable bool, err error) {
	snapshot, err := model.ParseSnapshot(raw)
	if err != nil {
		return in, query, false, err
	}
	query, usable = statements.NewRequest(snapshot, s.params)
	return flow.Input{Params: s.params, Snapshot: snapshot}, query, usable, nil
}

func (s *Service) Benchmark(ctx context.Context, instruments []string, start, end, knownBy time.Time) (record.Record, error) {
	reaction, err := s.reader.Benchmark(ctx, instruments, start, end, knownBy)
	if err != nil {
		return nil, err
	}
	return benchmarkDocument(reaction)
}
