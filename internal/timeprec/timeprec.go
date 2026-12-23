package timeprec

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Anchor string

const (
	AnchorNone        Anchor = ""
	AnchorStart       Anchor = "START"
	AnchorEnd         Anchor = "END"
	AnchorUnspecified Anchor = "UNSPECIFIED"
)

const (
	incomplete     = "INCOMPLETE"
	publishedField = "published_at"
	publishedPrec  = "published_prec"
	secondsUnit    = "s"
)

type Timestamp struct {
	Value     *time.Time
	Precision string
	Reason    string
	Anchor    Anchor
}

type PropagateOptions struct {
	PrecisionAliases []string
	BucketSize       string
	MissingReason    string
	Mapping          bool
}

func New(value *time.Time, precision, reason string, anchor Anchor) (Timestamp, error) {
	if value != nil {
		at := micros(*value)
		value = &at
	}
	if precision == "" {
		if reason == "" {
			return Timestamp{}, fault.Value("Unknown precision requires an explicit reason")
		}
	} else {
		misplaced := value == nil && precision != CollectionOnly
		if !misplaced {
			canonical, err := NormalizePrecision(precision, nil)
			if err != nil {
				return Timestamp{}, err
			}
			misplaced = canonical != precision
		}
		if misplaced {
			return Timestamp{}, fault.Value(
				"Timestamp requires a value or explicitly COLLECTION_ONLY missing occurrence")
		}
	}
	switch anchor {
	case AnchorNone:
	case AnchorStart, AnchorEnd, AnchorUnspecified:
		if _, bucketed := bucketSizeOf(precision); !bucketed {
			return Timestamp{}, fault.Value("Bucket anchor requires explicit bucket precision")
		}
	default:
		return Timestamp{}, fault.Value("Unsupported timestamp bucket anchor")
	}
	return Timestamp{Value: value, Precision: precision, Reason: reason, Anchor: anchor}, nil
}

func ExactAt(t time.Time) Timestamp {
	t = micros(t)
	return Timestamp{Value: &t, Precision: Exact}
}

func CollectionClock(t time.Time) Timestamp {
	t = micros(t)
	return Timestamp{Value: &t, Precision: CollectionOnly}
}

func Missing(reason string) Timestamp {
	if reason == "" {
		reason = incomplete
	}
	return Timestamp{Reason: reason}
}

func ChosenBoundary(t time.Time, precision string) (Timestamp, error) {
	normalized, err := NormalizePrecision(nullable(precision), nil)
	if err != nil {
		return Timestamp{}, err
	}
	if normalized == "" || normalized == CollectionOnly {
		return Timestamp{}, fault.Value(
			"Chosen boundaries require a value and explicit EXACT or BUCKET(size) precision")
	}
	return New(&t, normalized, "", AnchorNone)
}

type declared struct {
	value       any
	precisions  []any
	anchors     []any
	reason      any
	namesAnchor bool
}

func (d *declared) addPrecision(v any) {
	if v != nil {
		d.precisions = append(d.precisions, v)
	}
}

func (d *declared) addAnchor(v any, named bool) {
	d.namesAnchor = d.namesAnchor || named
	if v != nil {
		d.anchors = append(d.anchors, v)
	}
}

func (d *declared) addReason(v any) {
	if !record.Truthy(d.reason) {
		d.reason = v
	}
}

func asMapping(v any) (record.Record, bool) {
	switch x := v.(type) {
	case record.Record:
		return x, true
	case record.Object:
		return x.Record(), true
	}
	return nil, false
}

func canonicalPrecisionField(field string) string {
	if field == publishedField {
		return publishedPrec
	}
	return field + "_prec"
}

func readDeclared(r record.Record, field string, aliases []string) declared {
	d := declared{value: r[field]}
	if nested, ok := asMapping(d.value); ok {
		value, found := nested["value"]
		if !found {
			value = nested["ts"]
		}
		d.value = value
		d.addPrecision(nested["precision"])
		d.addPrecision(nested["prec"])
		d.reason = nested["precision_reason"]
		anchor, named := nested["bucket_anchor"]
		d.addAnchor(anchor, named)
	}
	anchor, named := r[field+"_bucket_anchor"]
	d.addAnchor(anchor, named)
	names := []string{canonicalPrecisionField(field), field + "_prec", field + "_precision"}
	names = append(names, aliases...)
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		d.addPrecision(r[name])
		d.addReason(r[name+"_reason"])
	}
	return d
}

func (d *declared) anchor(field string) (Anchor, error) {
	if len(d.anchors) == 0 {
		return AnchorNone, nil
	}
	for _, other := range d.anchors[1:] {
		if !record.Equal(other, d.anchors[0]) {
			return "", fault.Value("Conflicting timestamp bucket anchors for %s", field)
		}
	}
	text, ok := d.anchors[0].(string)
	if !ok || text == "" {
		text = "?"
	}
	return Anchor(text), nil
}

func (d *declared) precision(field string, bucketSize any) (string, error) {
	first := ""
	conflict := false
	for i, item := range d.precisions {
		normalized, err := NormalizePrecision(item, bucketSize)
		if err != nil {
			return "", err
		}
		if i == 0 {
			first = normalized
		}
		conflict = conflict || !equivalent(first, normalized)
	}
	if conflict {
		return "", fault.Value("Conflicting timestamp precision declarations for %s", field)
	}
	return first, nil
}

func Propagate(r record.Record, field string, o PropagateOptions) (Timestamp, error) {
	var bucketSize any
	if o.BucketSize != "" {
		bucketSize = o.BucketSize
	} else if seconds := r[field+"_bucket_size_s"]; seconds != nil {
		bucketSize = [2]any{seconds, secondsUnit}
	}
	d := readDeclared(r, field, o.PrecisionAliases)
	anchor, err := d.anchor(field)
	if err != nil {
		return Timestamp{}, err
	}
	precision, err := d.precision(field, bucketSize)
	if err != nil {
		return Timestamp{}, err
	}
	if _, bucketed := bucketSizeOf(precision); bucketed && anchor == AnchorNone && d.namesAnchor {
		anchor = AnchorUnspecified
	}
	missing := o.MissingReason
	if missing == "" {
		missing = incomplete
	}
	if d.value == nil {
		d.addReason(r[field+"_reason"])
		d.addReason(missing)
		if precision != CollectionOnly {
			precision = ""
		}
		return New(nil, precision, record.PyStr(d.reason), AnchorNone)
	}
	at, err := ParseTime(d.value)
	if err != nil {
		return Timestamp{}, err
	}
	reason := ""
	if precision == "" {
		d.addReason(missing)
		reason = record.PyStr(d.reason)
	}
	return New(&at, precision, reason, anchor)
}

func (t Timestamp) IsZero() bool {
	return t == Timestamp{}
}

func (t Timestamp) Time() time.Time {
	if t.Value == nil {
		return time.Time{}
	}
	return *t.Value
}

func (t Timestamp) Offset(d time.Duration) Timestamp {
	if t.Value != nil {
		moved := micros(t.Value.Add(d))
		t.Value = &moved
	}
	return t
}

func (t Timestamp) Bounds() (start, end time.Time, ok bool) {
	if t.Value == nil || t.Precision == "" || t.Precision == CollectionOnly {
		return time.Time{}, time.Time{}, false
	}
	point := *t.Value
	if t.Precision == Exact {
		return point, point, true
	}
	if t.Anchor == AnchorUnspecified {
		return time.Time{}, time.Time{}, false
	}
	size, err := BucketDuration(t.Precision)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	if t.Anchor == AnchorEnd {
		return point.Add(-size), point, true
	}
	return point, point.Add(size), true
}

func (t Timestamp) Fields(field string) record.Record {
	sibling := canonicalPrecisionField(field)
	var value any
	if t.Value != nil {
		value = ISO(*t.Value)
	}
	out := record.Record{
		field:               value,
		sibling:             nullable(t.Precision),
		sibling + "_reason": nullable(t.Reason),
	}
	if t.Anchor != AnchorNone {
		out[field+"_bucket_anchor"] = string(t.Anchor)
	}
	if field == publishedField {
		t.addPublished(out)
	}
	return out
}

func (t Timestamp) addPublished(out record.Record) {
	out["published_at_precision"] = nullable(t.Precision)
	out["published_at_bucket_size_s"] = nil
	if size, ok := bucketSizeOf(t.Precision); ok {
		seconds := sizeSeconds(size)
		out[publishedPrec] = bareBucket
		if seconds.IsInteger() {
			out["published_at_bucket_size_s"] = json.Number(wholeText(seconds))
		} else {
			out["published_at_bucket_size_s"] = seconds.String()
		}
	}
	if t.Value == nil {
		out["published_at_reason"] = t.Reason
		if t.Reason == "" {
			out["published_at_reason"] = incomplete
		}
	}
}

func (t Timestamp) Into(r record.Record, field string) {
	for key, value := range t.Fields(field) {
		r[key] = value
	}
}
