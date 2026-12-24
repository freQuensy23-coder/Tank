package card

import (
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	day         = 24 * time.Hour
	minuteClock = "15:04Z"
	dateClock   = "2006-01-02 15:04Z"
)

func words(value any) string {
	return pytext.Lower(strings.ReplaceAll(record.PyStr(value), "_", " "))
}

func available(value, reason any) string {
	if value == nil {
		return "n/a (" + words(reason) + ")"
	}
	return record.PyStr(value)
}

func either(value any, fallback string) string {
	if !record.Truthy(value) {
		return fallback
	}
	return record.PyStr(value)
}

func percentage(value any, format string) (string, error) {
	fraction, err := num.FromAny(value)
	if err != nil {
		return "", err
	}
	text, err := num.Format(num.Mul(fraction, pydec.FromInt(100)), format)
	return text + "%", err
}

func percent(value any) (string, error) {
	if value == nil {
		return "n/a (not available)", nil
	}
	return percentage(value, ".2f")
}

func tokenUnit(token any) string {
	text := record.PyStr(token)
	return text[strings.LastIndexByte(text, ':')+1:]
}

func tokenName(token any, labels record.Record) string {
	if token == nil {
		return "n/a (token unavailable)"
	}
	text := record.PyStr(token)
	if label, ok := labels[text]; ok {
		return record.PyStr(label)
	}
	if name, ok := strings.CutPrefix(text, "UNRESOLVED:"); ok {
		return name + " (unresolved)"
	}
	if at := strings.LastIndexByte(text, ':'); at > 0 {
		return text[:at] + " (" + text[at+1:] + ")"
	}
	return text
}

func windowName(value any) string {
	return pytext.Lower(strings.TrimPrefix(record.PyStr(value), "W"))
}

func whyContent(text, label string) string {
	rest := pytext.LStrip(text)
	size := pytext.Len(label)
	if !strings.EqualFold(pytext.Slice(rest, 0, size), label) {
		return text
	}
	content, found := strings.CutPrefix(pytext.LStrip(pytext.Slice(rest, size, pytext.Len(rest))), ":")
	if !found {
		return text
	}
	return pytext.LStrip(content)
}

func clockText(r record.Record, field string, publication bool) (string, error) {
	stamp, err := timeprec.Propagate(r, field, timeprec.PropagateOptions{})
	if err != nil {
		return "", err
	}
	switch {
	case stamp.Value == nil:
		return "n/a (timestamp unavailable)", nil
	case stamp.Precision == "":
		return "n/a (time precision unknown)", nil
	case stamp.Precision == timeprec.CollectionOnly && publication:
		return "n/a (publication time unavailable; collected " + stamp.Value.Format(minuteClock) + ")", nil
	case stamp.Precision == timeprec.CollectionOnly:
		return stamp.Value.Format(minuteClock) + " (collection)", nil
	case stamp.Precision == timeprec.Exact:
		return stamp.Value.Format(minuteClock), nil
	}
	duration, err := timeprec.BucketDuration(stamp.Precision)
	if err != nil {
		return "", err
	}
	low, high, known := stamp.Bounds()
	if !known {
		return "n/a (bucket edge unknown; " + stamp.Precision + ")", nil
	}
	if duration == day && low.Equal(low.Truncate(day)) {
		return low.Format(time.DateOnly) + " (day precision)", nil
	}
	layout := "15:04:05.999999Z"
	if duration >= day || !low.Truncate(day).Equal(high.Truncate(day)) {
		layout = dateClock
	} else if duration >= time.Minute {
		layout = minuteClock
	}
	return low.Format(layout) + "–" + high.Format(layout) + " (" + stamp.Precision + ", end exclusive)", nil
}

func missingRevenue(reason any, captured bool) string {
	switch reason {
	case "NO_CAPTURED_FUNDAMENTALS":
		return "n/a (not captured)"
	case "ONLY_FUTURE_FUNDAMENTALS":
		return "n/a (not available by cutoff)"
	case "PROVIDER_METRIC_NOT_SUPPORTED", "NO_SUPPORTED_PUBLIC_FEES_ADAPTER":
		return "n/a (provider metric unsupported)"
	case "NO_PUBLIC_FEES_ADAPTER_MATCHING_TOKEN_IDENTITY":
		return "n/a (no verified provider match)"
	}
	if captured {
		return "n/a (incomplete provider data)"
	}
	return "n/a (not captured)"
}

func revenueClock(value any) (string, error) {
	if !record.Truthy(value) {
		return "n/a (time unavailable)", nil
	}
	at, err := timeprec.ParseTime(value)
	return at.Format(dateClock), err
}

func valuedPeriod(protocol record.Record) record.Record {
	for _, period := range doc.Records(protocol, "periods") {
		if period["value"] != nil {
			return period
		}
	}
	return nil
}

func hasRevenue(truth record.Record) bool {
	for _, protocol := range doc.Records(doc.MapAt(truth, "supply", "holders_revenue"), "protocols") {
		if valuedPeriod(protocol) != nil || record.Path(protocol, "latest_chart_point", "value") != nil {
			return true
		}
	}
	return false
}

func holdersRevenue(truth record.Record) (string, error) {
	observed := doc.MapAt(truth, "supply", "holders_revenue")
	protocols := doc.Records(observed, "protocols")
	if len(protocols) == 0 {
		return "holders revenue: " + missingRevenue(observed["reason"], len(observed) > 0), nil
	}
	var parts, notes []string
	scalar := false
	for _, protocol := range protocols {
		unit := " " + record.PyStr(protocol["unit"])
		value := missingRevenue(protocol["reason"], true)
		if period := valuedPeriod(protocol); period != nil {
			scalar = true
			value = record.PyStr(period["value"]) + unit + "/" + record.PyStr(period["provider_period"])
		} else if point := record.Map(protocol, "latest_chart_point"); len(point) > 0 {
			at, err := revenueClock(point["provider_timestamp"])
			if err != nil {
				return "", err
			}
			value = record.PyStr(point["value"]) + unit + " chart point " + at + " (period unknown)"
		}
		parts = append(parts, record.PyStr(protocol["protocol"])+" "+value)
	}
	if scalar {
		at, err := revenueClock(observed["as_of"])
		if err != nil {
			return "", err
		}
		notes = append(notes, "observed "+at)
	}
	if observed["status"] == "STALE" {
		notes = append(notes, "stale")
	}
	if !record.Truthy(record.Path(observed, "coverage", "24h", "complete")) {
		notes = append(notes, "partial 24h coverage")
	}
	text := "DefiLlama reports holders revenue: " + strings.Join(parts, "; ")
	if len(notes) > 0 {
		text += " (" + strings.Join(notes, "; ") + ")"
	}
	return text, nil
}

func dataLimit(confidence record.Record) string {
	limiting := record.Map(confidence, "limiting")
	if len(limiting) == 0 {
		if confidence["class"] == "HIGH" {
			return "none recorded"
		}
		return "n/a (limiting input unavailable)"
	}
	condition := ""
	if value, ok := limiting["condition"]; ok {
		condition = record.PyStr(value)
	}
	label := conditionLabel(condition)
	reason := limiting["reason"]
	if !record.Truthy(reason) || reason == "INCOMPLETE" || reason == "NOT_AVAILABLE" || reason == "NOT_ESTIMABLE" ||
		reason == "UNKNOWN" {
		return label
	}
	return label + ": " + words(reason)
}

func conditionLabel(condition string) string {
	lower := pytext.Lower(condition)
	switch {
	case strings.Contains(lower, "spot_coverage"):
		return "Spot venue coverage is incomplete"
	case strings.Contains(lower, "derivatives_coverage"):
		return "Synchronized native OI coverage is incomplete"
	case strings.Contains(lower, "freshness"):
		return "Some inputs are outside their observation cadence"
	case condition == "":
		return "Input incomplete"
	}
	return pytext.Capitalize(strings.ReplaceAll(condition, "_", " "))
}

func mainUnknown(s section) string {
	limit := dataLimit(record.Map(s.truth, "data_confidence"))
	if s.outlook["confidence"] == "HIGH" {
		return limit
	}
	limiting := record.Map(s.outlook, "confidence_limiting")
	if len(limiting) == 0 {
		limiting = record.Map(s.decision, "confidence_limiting")
	}
	if text := limiting["text"]; record.Truthy(text) {
		return record.PyStr(text)
	}
	if limiting["input"] == "data" || limit != "none recorded" {
		return limit
	}
	return "n/a (limiting input not recorded)"
}

func isScheme(name string) bool {
	for i, c := range []byte(name) {
		letter := c|0x20 >= 'a' && c|0x20 <= 'z'
		if !letter && (i == 0 || (c < '0' || c > '9') && !strings.ContainsRune("+-.", rune(c))) {
			return false
		}
	}
	return name != ""
}

func hostname(url string) string {
	url = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(strings.TrimLeftFunc(url, func(r rune) bool { return r <= ' ' }))
	if name, rest, found := strings.Cut(url, ":"); found && isScheme(name) {
		url = rest
	}
	rest, found := strings.CutPrefix(url, "//")
	if !found {
		return ""
	}
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	rest = rest[strings.LastIndexByte(rest, '@')+1:]
	if bracketed, ok := strings.CutPrefix(rest, "["); ok {
		rest, _, _ = strings.Cut(bracketed, "]")
	} else {
		rest, _, _ = strings.Cut(rest, ":")
	}
	name, zone, zoned := strings.Cut(rest, "%")
	if zoned {
		zone = "%" + zone
	}
	return pytext.Lower(name) + zone
}
