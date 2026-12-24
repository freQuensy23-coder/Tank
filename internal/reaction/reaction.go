package reaction

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type checkpoint struct {
	name   string
	offset time.Duration
}

var checkpoints = []checkpoint{
	{"PRE_24H", -24 * time.Hour}, {"PRE_4H", -4 * time.Hour}, {"PRE_1H", -time.Hour}, {"POST_15M", 15 * time.Minute},
	{"POST_1H", time.Hour}, {"POST_4H", 4 * time.Hour}, {"POST_24H", 24 * time.Hour}, {"POST_72H", 72 * time.Hour},
}

var benchmarks = []string{"bitcoin:BTC", "ethereum:ETH"}

type Deps struct {
	Store *store.Store
	Truth contracts.Truth
	Gen   *config.Generation
	Clock clock.Clock
}

type Service struct {
	store *store.Store
	truth contracts.Truth
	clock clock.Clock
	build string
	spot  map[string][]string
}

func New(d Deps) (*Service, error) {
	if d.Store == nil || d.Truth == nil || d.Gen == nil || d.Clock == nil {
		return nil, fault.Config("The reaction needs a store, the truth engine, a configuration and a clock")
	}
	registry, err := d.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	return &Service{store: d.Store, truth: d.Truth, clock: d.Clock, build: d.Gen.CodeVersion(), spot: spotInstruments(registry)}, nil
}

func spotInstruments(registry record.Record) map[string][]string {
	found := map[string][]string{}
	for _, value := range record.List(registry, "instruments") {
		row, _ := value.(record.Record)
		token := record.Str(row, "token_id")
		if slices.Contains(benchmarks, token) && row["market_type"] == "SPOT" && row["active"] == true {
			found[token] = append(found[token], record.Str(row, "instrument_id"))
		}
	}
	for _, instruments := range found {
		slices.Sort(instruments)
	}
	return found
}

func (s *Service) Measure(ctx context.Context, eventID, tokenID string) (record.Object, error) {
	event, err := eventsdb.Get(ctx, s.store, eventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, fault.Value("Unknown event %s", eventID)
	}
	now := s.clock.Now()
	anchor, kind := Anchor(*event, now)
	analysed, tokens := scope(*event)
	if tokenID != "" {
		tokens = slices.DeleteFunc(tokens, func(token string) bool { return token != tokenID })
	}
	measured := make([]any, len(tokens))
	for i, token := range tokens {
		moments, err := s.token(ctx, token, slices.Contains(analysed, token), anchor, now)
		if err != nil {
			return nil, err
		}
		measured[i] = record.Object{{Key: "token_id", Value: token}, {Key: "checkpoints", Value: moments}}
	}
	var class any
	if event.Class != nil {
		class = string(*event.Class)
	}
	return record.Object{
		{Key: "event_id", Value: eventID}, {Key: "class", Value: class},
		{Key: "anchor", Value: record.Object{{Key: "type", Value: kind}, {Key: "ts", Value: timeprec.ISO(anchor)}}},
		{Key: "computed_at", Value: timeprec.ISO(now)}, {Key: "build", Value: s.build}, {Key: "tokens", Value: measured},
	}, nil
}

func Anchor(event rows.Event, now time.Time) (at time.Time, kind string) {
	if event.EventTime != nil && !event.EventTime.Before(now) {
		event.EventTime = nil
	}
	return eventdom.OwnTime(event)
}

func scope(event rows.Event) (analysed, tokens []string) {
	analysed = event.TokenIDs
	if event.Beneficiaries != nil {
		analysed = event.Beneficiaries.AnalysisSet
	}
	tokens = slices.Concat(analysed, benchmarks)
	slices.Sort(tokens)
	return analysed, slices.Compact(tokens)
}

func (c checkpoint) window(anchor time.Time) (start, end time.Time) {
	if c.offset < 0 {
		return anchor.Add(c.offset), anchor
	}
	return anchor, anchor.Add(c.offset)
}

func (s *Service) token(ctx context.Context, token string, analysed bool, anchor, now time.Time) ([]any, error) {
	moments := make([]any, len(checkpoints))
	for i, point := range checkpoints {
		start, end := point.window(anchor)
		if now.Before(end) {
			moments[i] = record.Object{
				{Key: "checkpoint", Value: point.name}, {Key: "status", Value: "NOT_REACHED"}, {Key: "window_end", Value: timeprec.ISO(end)},
			}
			continue
		}
		var values record.Object
		if analysed {
			truth, err := s.truth.Window(ctx, token, start, end, now)
			if err != nil {
				return nil, err
			}
			values = windowValues(truth)
		} else {
			measured, err := s.truth.Benchmark(ctx, s.spot[token], start, end, now)
			if err != nil {
				return nil, err
			}
			values = benchmarkValues(measured)
		}
		moments[i] = record.Object{
			{Key: "checkpoint", Value: point.name}, {Key: "status", Value: "MEASURED"}, {Key: "window_start", Value: timeprec.ISO(start)},
			{Key: "window_end", Value: timeprec.ISO(end)}, {Key: "values", Value: values},
		}
	}
	return moments, nil
}
