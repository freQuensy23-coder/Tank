package compute

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	marketTruthTool = "get_market_truth"
	minuteBucket    = "BUCKET(1m)"
	cutoffPrec      = "cutoff_prec"
	bucketSize      = "cutoff_bucket_size_s"
	mostTokens      = 5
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

func (s *Set) anchorOf(event rows.Event, args record.Record) (contracts.Anchor, error) {
	if !record.Truthy(args["public_at"]) {
		return contracts.Anchor{At: event.KnownAt, Kind: model.KnownAt, Exact: true}, nil
	}
	public, err := timeprec.ParseTime(args["public_at"])
	if err != nil {
		return contracts.Anchor{}, err
	}
	if public.After(s.Clock.Now()) {
		return contracts.Anchor{}, fault.Value("public_at cannot be later than now")
	}
	return contracts.Anchor{At: public, Kind: model.PublicAt, Exact: true}, nil
}

func (s *Set) calculate(
	ctx context.Context, event rows.Event, tokens []string, anchor contracts.Anchor, cutoff time.Time,
) ([]rows.Analysis, error) {
	if len(tokens) == 0 {
		return nil, nil
	}
	if err := s.Market.Escalate(ctx, event.EventID, tokens, anchor, s.Clock.Now()); err != nil {
		return nil, err
	}
	calculated := make([]rows.Analysis, len(tokens))
	for i, token := range tokens {
		analysis, err := s.Truth.Compute(ctx, event.EventID, token, cutoff)
		if err != nil {
			return nil, err
		}
		if analysis == nil {
			return nil, fault.Runtime("Market truth of %s was not calculated", token)
		}
		calculated[i] = *analysis
	}
	return calculated, nil
}

func distinct(tokens []string) []string {
	var kept []string
	for _, token := range tokens {
		if !slices.Contains(kept, token) {
			kept = append(kept, token)
		}
	}
	return kept
}

func (s *Set) prepareTruth(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
	args = record.CloneRecord(args)
	fields := record.Record{}
	if bucket, named := namedPrecision(args[cutoffPrec]); named {
		args[cutoffPrec] = bucket
	}
	tokens := distinct(record.Strings(args, "token_ids"))
	if len(tokens) > mostTokens {
		return nil, fault.Value("Ask for at most %d tokens in one call", mostTokens)
	}
	event, err := eventsdb.Get(ctx, s.Store, call.EventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, fault.Key(call.EventID)
	}
	anchor, err := s.anchorOf(*event, args)
	if err != nil {
		return nil, err
	}
	fresh := call.CalledAt.After(anchor.At) && !timeprec.MinuteFloor(call.CalledAt).After(anchor.At)
	if fresh && !record.Truthy(args["cutoff"]) {
		args["cutoff"], args[cutoffPrec] = timeprec.ISO(call.CalledAt), timeprec.Exact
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
	analyses, err := s.calculate(ctx, *event, tokens, anchor, stamp.Time())
	if err != nil {
		return nil, err
	}
	shown, err := s.writeFiles(ctx, call.SessionID, analyses)
	return preparedTruth{analyses: analyses, shown: shown, fields: fields}, err
}

func (s *Set) showTruth(
	_ context.Context, _ store.Tx, _ contracts.ToolCall, _ record.Record, prepared any,
) (any, error) {
	ready := prepared.(preparedTruth)
	result := record.CloneRecord(ready.fields)
	result["market_truth"] = ready.shown
	return result, nil
}
