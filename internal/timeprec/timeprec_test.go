package timeprec_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type goldenFns = map[string]func(golden.Case) (any, error)

func withArgs(fn func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		for i := range args {
			args[i] = withDecimal(args[i])
		}
		return fn(args)
	}
}

func withDecimal(v any) any {
	if text, ok := v.(golden.Decimal); ok {
		return pydec.MustParse(string(text))
	}
	return v
}

func optional(v any) string {
	s, _ := v.(string)
	return s
}

func fieldsAt(ts timeprec.Timestamp, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return ts.Fields("at"), nil
}

func TestParity_parse_time(t *testing.T) {
	golden.Run(t, "testdata/golden/parse.jsonl.gz", goldenFns{
		"parse_time": withArgs(func(args []any) (any, error) { return timeprec.ParseTime(args[0]) }),
		"iso": withArgs(func(args []any) (any, error) {
			at, err := timeprec.ParseTime(args[0])
			return timeprec.ISO(at), err
		}),
	}, golden.CompareOptions{})
}

func TestParity_precision(t *testing.T) {
	golden.Run(t, "testdata/golden/precision.jsonl.gz", goldenFns{
		"normalize": withArgs(func(args []any) (any, error) {
			precision, err := timeprec.NormalizePrecision(args[0], bucketSize(args[1].(string), args[2]))
			if precision == "" {
				return nil, err
			}
			return precision, err
		}),
		"bucket_microseconds": withArgs(func(args []any) (any, error) {
			d, err := timeprec.BucketDuration(optional(args[0]))
			return d.Microseconds(), err
		}),
		"boundary": withArgs(func(args []any) (any, error) {
			return fieldsAt(timeprec.ChosenBoundary(mustParse(args[0]), optional(args[1])))
		}),
		"timestamp": withArgs(func(args []any) (any, error) {
			var value *time.Time
			if args[0] != nil {
				at := mustParse(args[0])
				value = &at
			}
			return fieldsAt(timeprec.New(value, optional(args[1]), optional(args[2]), timeprec.Anchor(optional(args[3]))))
		}),
		"collection": withArgs(func(args []any) (any, error) {
			return timeprec.CollectionClock(mustParse(args[0])).Fields("created_at"), nil
		}),
	}, golden.CompareOptions{})
}

func bucketSize(kind string, size any) any {
	switch kind {
	case "tuple":
		pair := size.([]any)
		return [2]any{withDecimal(pair[0]), pair[1]}
	case "microseconds":
		count, err := size.(json.Number).Int64()
		if err != nil {
			panic(err)
		}
		return time.Duration(count) * time.Microsecond
	}
	return size
}

func mustParse(v any) time.Time {
	at, err := timeprec.ParseTime(v)
	if err != nil {
		panic(err)
	}
	return at
}

func TestParity_propagate_timestamp(t *testing.T) {
	golden.Run(t, "testdata/golden/propagate.jsonl.gz", goldenFns{
		"propagate": withArgs(func(args []any) (any, error) {
			field := args[1].(string)
			var aliases []string
			for _, alias := range args[2].([]any) {
				aliases = append(aliases, alias.(string))
			}
			ts, err := timeprec.Propagate(args[0].(record.Record), field, timeprec.PropagateOptions{
				PrecisionAliases: aliases, BucketSize: optional(args[3]), MissingReason: optional(args[4]),
			})
			if err != nil {
				return nil, err
			}
			bounds := []any{nil, nil}
			if start, end, ok := ts.Bounds(); ok {
				bounds = []any{start, end}
			}
			again, err := timeprec.Propagate(ts.Fields(field), field, timeprec.PropagateOptions{})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"fields": ts.Fields(field), "other": ts.Fields("other"), "bounds": bounds,
				"later": ts.Offset(time.Hour + time.Microsecond).Fields(field),
				"again": record.Equal(again.Fields(field), ts.Fields(field)),
			}, nil
		}),
	}, golden.CompareOptions{})
}

const at = "2026-10-18T00:00:00Z"

func propagated(t *testing.T, r record.Record, field string, aliases ...string) timeprec.Timestamp {
	t.Helper()
	ts, err := timeprec.Propagate(r, field, timeprec.PropagateOptions{PrecisionAliases: aliases})
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func refusal(t *testing.T, r record.Record, field, want string) {
	t.Helper()
	if _, err := timeprec.Propagate(r, field, timeprec.PropagateOptions{}); !fault.IsRefusal(err) || err.Error() != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func TestPort_test_collection_clock_policy_and_canonical_fields(t *testing.T) {
	got := timeprec.CollectionClock(mustParse(at)).Fields("created_at")
	want := record.Record{"created_at": at, "created_at_prec": "COLLECTION_ONLY", "created_at_prec_reason": nil}
	if !record.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestPort_test_propagation_preserves_bucket_duration_and_existing_sql_alias(t *testing.T) {
	source := record.Record{"published_prec": "BUCKET", "published_at_precision": "BUCKET(1d)", "published_at": at}
	ts, err := timeprec.Propagate(source, "published_at", timeprec.PropagateOptions{BucketSize: "86400s"})
	if err != nil || ts.Precision != "BUCKET(86400s)" {
		t.Fatal(ts, err)
	}
	fields := ts.Fields("published_at")
	if fields["published_prec"] != "BUCKET" || fields["published_at_bucket_size_s"] != json.Number("86400") {
		t.Fatal(fields)
	}
	if again := propagated(t, fields, "published_at"); again.Precision != "BUCKET(86400s)" {
		t.Fatal(again)
	}
	exact, err := timeprec.ChosenBoundary(mustParse(at), timeprec.Exact)
	if err != nil {
		t.Fatal(err)
	}
	exact.Into(fields, "published_at")
	if size, present := fields["published_at_bucket_size_s"]; size != nil || !present {
		t.Fatal(fields)
	}
	if again := propagated(t, fields, "published_at"); again.Precision != timeprec.Exact {
		t.Fatal(again)
	}
	later := ts.Offset(24 * time.Hour)
	if later.Precision != ts.Precision || timeprec.ISO(later.Time()) != "2026-10-19T00:00:00Z" {
		t.Fatal(later)
	}
}

func TestPort_test_legacy_unknown_never_infers_exact_from_microseconds(t *testing.T) {
	ts := propagated(t, record.Record{"cutoff": "2026-10-18T00:00:00.123456Z"}, "cutoff")
	if ts.Precision != "" || ts.Reason != "INCOMPLETE" || ts.Offset(time.Minute).Reason != "INCOMPLETE" {
		t.Fatal(ts)
	}
	if ts := propagated(t, record.Record{"last_item_at": nil}, "last_item_at"); ts.Value != nil {
		t.Fatal(ts)
	}
}

func TestPort_test_conflicting_aliases_refused_and_generic_alias_explicit(t *testing.T) {
	refusal(t, record.Record{"public_at": at, "public_at_prec": "EXACT", "public_at_precision": "BUCKET(1d)"},
		"public_at", "Conflicting timestamp precision declarations for public_at")
	raw := record.Record{"ts": at, "timestamp_precision": "EXACT"}
	if propagated(t, raw, "ts").Precision != "" || propagated(t, raw, "ts", "timestamp_precision").Precision != "EXACT" {
		t.Fatal("the generic alias is read only when named")
	}
}

func TestPort_test_nested_event_timestamp_and_selection_keep_precision(t *testing.T) {
	nested := record.Record{"value": at, "precision": "BUCKET_1D", "quote": "yesterday"}
	ts := propagated(t, record.Record{"event_time": nested}, "event_time")
	if ts.Fields("event_time")["event_time_prec"] != "BUCKET(1d)" || ts.Offset(-24*time.Hour).Precision != "BUCKET(1d)" {
		t.Fatal(ts)
	}
	ordered := record.Object{{Key: "value", Value: at}, {Key: "precision", Value: "BUCKET_1D"}}
	if propagated(t, record.Record{"event_time": ordered}, "event_time").Precision != "BUCKET(1d)" {
		t.Fatal("an ordered object is a mapping")
	}
}

func TestPort_test_missing_publication_preserves_declared_collection_only(t *testing.T) {
	ts := propagated(t, record.Record{
		"published_at": nil, "published_prec": "COLLECTION_ONLY", "published_at_reason": "NOT_ESTIMABLE",
	}, "published_at")
	if ts.Precision != "COLLECTION_ONLY" || ts.Value != nil || ts.Fields("published_at")["published_at_reason"] != "NOT_ESTIMABLE" {
		t.Fatal(ts)
	}
}

func TestPort_test_bucket_duration_and_bounds_preserve_explicit_anchor(t *testing.T) {
	for precision, want := range map[string]time.Duration{"BUCKET(300s)": 5 * time.Minute, "BUCKET_1D": 24 * time.Hour} {
		if d, err := timeprec.BucketDuration(precision); err != nil || d != want {
			t.Fatal(d, err)
		}
	}
	for _, precision := range []string{"BUCKET", "EXACT", "BUCKET(0.0000001s)", "BUCKET(99999w)", ""} {
		if _, err := timeprec.BucketDuration(precision); err == nil {
			t.Fatal(precision)
		}
	}
	anchor := mustParse("2026-10-18T00:03:00Z")
	bucket, err := timeprec.ChosenBoundary(anchor, "BUCKET(5m)")
	if err != nil {
		t.Fatal(err)
	}
	if start, end, ok := bucket.Bounds(); !ok || !start.Equal(anchor) || !end.Equal(anchor.Add(5*time.Minute)) {
		t.Fatal(start, end, ok)
	}
	if start, end, ok := timeprec.ExactAt(anchor).Bounds(); !ok || !start.Equal(end) {
		t.Fatal(start, end, ok)
	}
	for _, ts := range []timeprec.Timestamp{timeprec.CollectionClock(anchor), propagated(t, record.Record{"a": at}, "a"), {}} {
		if _, _, ok := ts.Bounds(); ok {
			t.Fatal(ts)
		}
	}
}

func TestPort_test_end_labelled_source_bucket_preserves_raw_time_and_roundtrips(t *testing.T) {
	ts := propagated(t, record.Record{"ts": at, "ts_prec": "BUCKET(1h)", "ts_bucket_anchor": "END"}, "ts")
	later := ts.Offset(time.Hour)
	start, end, ok := later.Bounds()
	if !ok || later.Anchor != timeprec.AnchorEnd || timeprec.ISO(start) != at || !end.Equal(start.Add(time.Hour)) {
		t.Fatal(later, start, end)
	}
	if again := propagated(t, ts.Fields("ts"), "ts"); !record.Equal(again.Fields("ts"), ts.Fields("ts")) {
		t.Fatal(again)
	}
}

func TestPort_test_unknown_source_bucket_edge_does_not_invent_an_interval(t *testing.T) {
	for _, anchor := range []any{"UNSPECIFIED", nil} {
		ts := propagated(t, record.Record{"ts": at, "ts_prec": "BUCKET(5m)", "ts_bucket_anchor": anchor}, "ts")
		if _, _, ok := ts.Bounds(); ok || ts.Anchor != timeprec.AnchorUnspecified {
			t.Fatal(ts)
		}
	}
	ts := propagated(t, record.Record{"ts": at, "ts_prec": "EXACT", "ts_bucket_anchor": nil}, "ts")
	if start, end, ok := ts.Bounds(); !ok || ts.Anchor != timeprec.AnchorNone || !start.Equal(end) {
		t.Fatal(ts)
	}
}

func TestPort_test_bucket_edge_cannot_upgrade_or_conflict_with_precision(t *testing.T) {
	for _, precision := range []any{"EXACT", "COLLECTION_ONLY", nil} {
		refusal(t, record.Record{"ts": at, "ts_prec": precision, "ts_bucket_anchor": "END"}, "ts",
			"Bucket anchor requires explicit bucket precision")
	}
	nested := record.Record{"value": at, "precision": "BUCKET(1h)", "bucket_anchor": "END"}
	refusal(t, record.Record{"ts": nested, "ts_bucket_anchor": "START"}, "ts",
		"Conflicting timestamp bucket anchors for ts")
}

func TestGoTimesAreAccepted(t *testing.T) {
	zone := time.FixedZone("x", 3*3600)
	local := time.Date(2026, 1, 2, 3, 4, 5, 6789, zone)
	for _, v := range []any{local, &local} {
		if got, err := timeprec.ParseTime(v); err != nil || timeprec.ISO(got) != "2026-01-02T00:04:05.000006Z" {
			t.Fatal(got, err)
		}
	}
	var none *time.Time
	if _, err := timeprec.ParseTime(none); err == nil || err.Error() != "Invalid isoformat string: 'None'" {
		t.Fatal(err)
	}
	if got := timeprec.MinuteFloor(local); timeprec.ISO(got) != "2026-01-02T00:04:00Z" {
		t.Fatal(got)
	}
	if got := timeprec.FromTimestamp(-0.5); timeprec.ISO(got) != "1969-12-31T23:59:59.500000Z" {
		t.Fatal(got)
	}
}

func TestReasonThatIsNotTextBecomesText(t *testing.T) {
	ts := propagated(t, record.Record{"ts": at, "ts_prec_reason": json.Number("7")}, "ts")
	if ts.Reason != "7" {
		t.Fatal(ts)
	}
}

func TestTimestampHelpers(t *testing.T) {
	if !(timeprec.Timestamp{}).IsZero() || timeprec.Missing("A").IsZero() || !timeprec.Missing("A").Time().IsZero() {
		t.Fatal("zero value")
	}
	if timeprec.Missing("").Reason != "INCOMPLETE" || timeprec.Missing("A").Offset(time.Hour).Value != nil {
		t.Fatal("missing")
	}
	ts := timeprec.ExactAt(mustParse(at))
	ts.Offset(time.Hour)
	if timeprec.ISO(ts.Time()) != at {
		t.Fatal("Offset changed its receiver")
	}
}
