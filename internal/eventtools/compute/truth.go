package compute

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/eventtime"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	marketTruthTool = "get_market_truth"
	minuteBucket    = "BUCKET(1m)"
	cutoffPrec      = "cutoff_prec"
	bucketSize      = "cutoff_bucket_size_s"
)

type preparedTruth struct {
	analyses []rows.Analysis
	shown    []any
	fields   record.Record
}

func namedPrecision(name any) (bucket string, ok bool) {
	switch name {
	case "SECOND":
		return "BUCKET(1s)", true
	case "MINUTE":
		return minuteBucket, true
	case "HOUR":
		return "BUCKET(1h)", true
	}
	return "", false
}

func boundary(args record.Record, called time.Time) (timeprec.Timestamp, error) {
	at, fallback := timeprec.MinuteFloor(called), minuteBucket
	if given := args["cutoff"]; record.Truthy(given) {
		parsed, err := timeprec.ParseTime(given)
		if err != nil {
			return timeprec.Timestamp{}, err
		}
		at, fallback = parsed, timeprec.Exact
	}
	var size any
	if seconds := args[bucketSize]; record.Truthy(seconds) {
		size = [2]any{seconds, "s"}
	}
	precision, given := args[cutoffPrec]
	if !given {
		precision = fallback
	}
	normalized, err := timeprec.NormalizePrecision(precision, size)
	if err != nil {
		return timeprec.Timestamp{}, err
	}
	return timeprec.ChosenBoundary(at, normalized)
}

func (s *Set) allowTruth(ctx context.Context, event rows.Event, tokens []string) error {
	assessment, err := AssessmentView(event, marketTruthTool)
	if err != nil {
		return err
	}
	managed, err := ManagedTokens(ctx, s.Store, event.EventID)
	if err != nil {
		return err
	}
	class := assessment["class"]
	outside := func(allowed func(token string) bool) bool {
		return slices.ContainsFunc(tokens, func(token string) bool { return !managed[token] && !allowed(token) })
	}
	if class != string(rows.ClassMajor) && class != string(rows.ClassShock) &&
		outside(func(string) bool { return false }) {
		return fault.Value("Market escalation requires MAJOR+ or existing call/shown-token management")
	}
	analysed := eventdom.Mentioned(event)
	if event.Beneficiaries != nil {
		analysed = event.Beneficiaries.AnalysisSet
	}
	if outside(func(token string) bool { return slices.Contains(analysed, token) }) {
		return fault.Value("token_ids outside analysis set")
	}
	return nil
}

func (s *Set) calculate(
	ctx context.Context, snapshot eventsdb.Snapshot, tokens []string, cutoff time.Time,
) ([]rows.Analysis, error) {
	if len(tokens) == 0 {
		return nil, nil
	}
	event, now, reached := snapshot.Event, s.Clock.Now(), cutoff
	if reached.After(now) {
		reached = now
	}
	anchor, err := eventtime.EventAnchor(WithPrecision(eventdom.EventView(snapshot, eventdom.Derived{}), event), &reached)
	if err != nil {
		return nil, err
	}
	known := map[string]rows.Analysis{}
	var orders []contracts.TokenPriority
	for _, token := range tokens {
		if _, ordered := known[token]; !ordered {
			known[token] = rows.Analysis{}
			orders = append(orders, contracts.TokenPriority{TokenID: token})
		}
	}
	from := contracts.Anchor{At: anchor.TS.Time(), Kind: anchor.Type, Exact: anchor.TS.Precision == timeprec.Exact}
	if err := s.Market.Escalate(ctx, event.EventID, orders, from, now); err != nil {
		return nil, err
	}
	for _, order := range orders {
		analysis, err := s.Truth.Compute(ctx, event.EventID, order.TokenID, cutoff)
		if err != nil {
			return nil, err
		}
		if analysis == nil {
			return nil, fault.Runtime("Market truth of %s was not calculated", order.TokenID)
		}
		known[order.TokenID] = *analysis
	}
	calculated := make([]rows.Analysis, len(tokens))
	for i, token := range tokens {
		calculated[i] = known[token]
	}
	return calculated, nil
}

func (s *Set) prepareTruth(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
	args = record.CloneRecord(args)
	fields := record.Record{}
	if bucket, named := namedPrecision(args[cutoffPrec]); named {
		args[cutoffPrec] = bucket
	}
	snapshot, err := eventsdb.Load(ctx, s.Store, call.EventID)
	if err != nil {
		return nil, err
	}
	tokens := record.Strings(args, "token_ids")
	if err := s.allowTruth(ctx, snapshot.Event, tokens); err != nil {
		return nil, err
	}
	stamp, err := boundary(args, call.CalledAt)
	if err != nil {
		return nil, err
	}
	minute, err := timeprec.ChosenBoundary(timeprec.MinuteFloor(stamp.Time()), minuteBucket)
	if err != nil {
		return nil, err
	}
	stamp.Into(fields, "requested_cutoff")
	minute.Into(fields, "cutoff_minute")
	analyses, err := s.calculate(ctx, snapshot, tokens, stamp.Time())
	if err != nil {
		return nil, err
	}
	shown, err := s.writeFiles(ctx, call.SessionID, analyses)
	return preparedTruth{analyses: analyses, shown: shown, fields: fields}, err
}

func (s *Set) showTruth(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, _ record.Record, prepared any,
) (any, error) {
	ready := prepared.(preparedTruth)
	result := record.CloneRecord(ready.fields)
	result["market_truth"] = ready.shown
	event, err := eventsdb.Get(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if event != nil && event.Beneficiaries != nil && !terminal(*event) {
		least, err := s.rank(ctx, tx, *event, ready.analyses)
		if err != nil {
			return nil, err
		}
		result["least_repriced_edge"] = least
	}
	return result, s.OpsCards.Event(ctx, tx, call.EventID)
}

func terminal(event rows.Event) bool {
	return event.Lifecycle == rows.LifecycleClosed || event.Lifecycle == rows.LifecycleMerged
}

func (s *Set) rank(ctx context.Context, tx store.Tx, event rows.Event, returned []rows.Analysis) (any, error) {
	mapped, now := *event.Beneficiaries, s.Clock.Now()
	newest := map[string]rows.Analysis{}
	for _, analysis := range returned {
		newest[analysis.TokenID] = analysis
	}
	read := map[string]bool{}
	for _, edge := range mapped.Edges {
		token := record.Str(edge, "token_id")
		if read[token] || token == "" || !eventdom.IsCurrent(edge) || !record.Truthy(edge["credible"]) {
			continue
		}
		read[token] = true
		analysis, err := NewestAnalysis(ctx, tx, event.EventID, token, now)
		if err != nil {
			return nil, err
		}
		if answered, asked := newest[token]; analysis != nil && (!asked || !analysis.Cutoff.Before(answered.Cutoff)) {
			newest[token] = *analysis
		}
	}
	least := eventdom.LeastRepriced(mapped, newest)
	mapped.LeastRepriced = &least
	event.Beneficiaries = &mapped
	if err := eventsdb.Save(ctx, tx, event); err != nil {
		return nil, err
	}
	for _, edge := range mapped.Edges {
		if least.EdgeID != nil && eventdom.IsCurrent(edge) && record.Str(edge, "edge_id") == *least.EdgeID {
			return record.Record{
				"edge_id": edge["edge_id"], "token_id": edge["token_id"], "role": edge["role"], "layer": edge["layer"],
			}, nil
		}
	}
	return nil, nil
}
