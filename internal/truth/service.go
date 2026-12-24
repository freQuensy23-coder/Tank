package truth

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/eventtime"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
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
	loser          = "LOSER"

	databaseTime = `SELECT clock_timestamp()`
)

type Deps struct {
	Store      *store.Store
	ClickHouse *clickhouse.Client
	Gen        *config.Generation
	Clock      clock.Clock
	IDs        clock.IDGen
	Log        *slog.Logger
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
	return s, nil
}

func (s *Service) Close() { s.runner.close() }

func (s *Service) Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	return s.runner.compute(ctx, request{eventID, tokenID, cutoff.UTC()})
}

func (s *Service) Refresh(ctx context.Context, eventID, tokenID string, cutoff time.Time) error {
	return s.runner.refresh(ctx, request{eventID, tokenID, cutoff.UTC()})
}

func (s *Service) assess(ctx context.Context, r request) (*rows.Analysis, error) {
	subject, err := s.subject(ctx, r.eventID, r.cutoff)
	if err != nil {
		return nil, err
	}
	waited, err := s.market.Wait(ctx, r.eventID, r.tokenID, subject.anchor.At, captureWait)
	if err != nil {
		return nil, err
	}
	if waited["status"] == notRequested {
		return nil, fault.Runtime("Required durable event capture was not scheduled")
	}
	from := r.cutoff
	if subject.anchor.At.Before(from) {
		from = subject.anchor.At
	}
	if err := s.market.Repair(ctx, r.tokenID, from.Add(-repairLookback), r.cutoff, repairBudget); err != nil {
		return nil, err
	}
	began, err := s.now(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := s.market.Snapshot(ctx, r.eventID, r.tokenID, contracts.Moment{Cutoff: r.cutoff, Assembled: began}, &subject.anchor)
	if err != nil {
		return nil, err
	}
	if err := subject.describe(snapshot, r.tokenID); err != nil {
		return nil, err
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

type subject struct {
	event  rows.Event
	view   record.Record
	anchor contracts.Anchor
	origin record.Record
}

func (s *Service) subject(ctx context.Context, eventID string, cutoff time.Time) (subject, error) {
	loaded, err := eventsdb.Load(ctx, s.store, eventID)
	if errors.Is(err, eventsdb.ErrNotFound) {
		return subject{}, fault.Value("Market truth event does not exist")
	}
	if err != nil {
		return subject{}, err
	}
	reached := cutoff
	if now := s.clock.Now(); reached.After(now) {
		reached = now
	}
	view := eventdom.EventView(loaded, eventdom.Derived{})
	view["known_to_us_at_prec"], view["public_at_prec"] = timeprec.CollectionOnly, publicPrecision(loaded.Event)
	selected, err := eventtime.EventAnchor(view, &reached)
	if err != nil {
		return subject{}, err
	}
	return subject{loaded.Event, view, contracts.Anchor{
		At: selected.TS.Time(), Kind: selected.Type, Exact: selected.TS.Precision == timeprec.Exact,
	}, selected.Record()}, nil
}

func publicPrecision(event rows.Event) any {
	if event.PublicPrecision == nil {
		return nil
	}
	switch *event.PublicPrecision {
	case rows.PrecisionExact:
		return timeprec.Exact
	case rows.PrecisionHour:
		return "BUCKET(1h)"
	case rows.PrecisionDay:
		return "BUCKET(1d)"
	}
	return nil
}

func (s subject) describe(snapshot record.Record, tokenID string) error {
	snapshot["event_id"], snapshot["token_id"], snapshot["anchor"] = s.event.EventID, tokenID, s.origin
	if s.view["public_at"] != nil {
		public, err := timeprec.Propagate(s.view, "public_at", timeprec.PropagateOptions{})
		if err != nil {
			return err
		}
		public.Into(snapshot, "event_public_at")
	}
	s.direct(snapshot, tokenID)
	return nil
}

func (s subject) direct(snapshot record.Record, tokenID string) {
	if s.event.Beneficiaries == nil {
		return
	}
	var chosen record.Record
	for _, edge := range s.event.Beneficiaries.Edges {
		if record.Str(edge, "token_id") == tokenID && (chosen == nil || newerEdge(edge, chosen) > 0) {
			chosen = edge
		}
	}
	if chosen == nil {
		return
	}
	snapshot["expected_direction"] = "BULLISH"
	if chosen["role"] == loser {
		snapshot["expected_direction"] = loser
	}
}

func newerEdge(a, b record.Record) int {
	if current := eventdom.IsCurrent(a); current != eventdom.IsCurrent(b) {
		if current {
			return 1
		}
		return -1
	}
	return cmp.Compare(record.Str(a, "edge_id"), record.Str(b, "edge_id"))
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
	return document(in)
}

func (s *Service) input(raw record.Record) (in flow.Input, query statements.Request, usable bool, err error) {
	snapshot, err := model.ParseSnapshot(raw)
	if err != nil {
		return in, query, false, err
	}
	query, usable = statements.NewRequest(snapshot, s.params)
	return flow.Input{Params: s.params, Snapshot: snapshot}, query, usable, nil
}

func (s *Service) Conditions(
	ctx context.Context, eventID, tokenID string, m contracts.Moment, reqs []condexpr.Requirement,
) (record.Record, error) {
	var about subject
	var anchor *contracts.Anchor
	if eventID != "" {
		var err error
		if about, err = s.subject(ctx, eventID, m.Cutoff); err != nil {
			return nil, err
		}
		anchor = &about.anchor
	}
	snapshot, err := s.market.ConditionSnapshot(ctx, eventID, tokenID, m, anchor, reqs)
	if err != nil {
		return nil, err
	}
	snapshot["event_id"], snapshot["token_id"] = eventID, tokenID
	if anchor != nil {
		snapshot["anchor"] = about.origin
	}
	if condition.NeedsDirection(reqs) {
		about.direct(snapshot, tokenID)
	}
	in, query, usable, err := s.input(snapshot)
	if err != nil {
		return nil, err
	}
	if usable {
		if in.Evidence, err = s.gather(ctx, query, condition.NeedsOf(in.Snapshot, reqs)); err != nil {
			return nil, err
		}
	}
	return condition.Values(in, reqs)
}

func (s *Service) Window(ctx context.Context, tokenID string, from, cutoff, knownBy time.Time) (record.Record, error) {
	anchor := contracts.Anchor{At: from, Kind: model.KnownAt, Exact: true}
	snapshot, err := s.market.Snapshot(ctx, "", tokenID, contracts.Moment{Cutoff: cutoff, Assembled: knownBy}, &anchor)
	if err != nil {
		return nil, err
	}
	return s.measure(ctx, snapshot)
}

func (s *Service) Benchmark(ctx context.Context, instruments []string, start, end, knownBy time.Time) (record.Record, error) {
	reaction, err := s.reader.Benchmark(ctx, instruments, start, end, knownBy)
	if err != nil {
		return nil, err
	}
	return benchmarkDocument(reaction)
}
