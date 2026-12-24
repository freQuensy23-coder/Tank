package eventtime

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Anchor struct {
	Type string
	TS   timeprec.Timestamp
}

func (a Anchor) Record() record.Record {
	out := record.Record{"type": a.Type}
	a.TS.Into(out, "ts")
	return out
}

func EventAnchor(event record.Record, at *time.Time) (Anchor, error) {
	start, verified, err := verifiedStart(event)
	if err != nil {
		return Anchor{}, err
	}
	if verified && (at == nil || start.Time().Before(*at)) {
		return Anchor{Type: "T0", TS: start}, nil
	}
	for _, candidate := range []struct{ field, kind string }{
		{"public_at", "T1"},
		{"known_to_us_at", "KNOWN_TO_US_AT"},
	} {
		if !record.Truthy(event[candidate.field]) {
			continue
		}
		selected, err := propagate(event, candidate.field)
		if err != nil {
			return Anchor{}, err
		}
		if selected.Value != nil {
			return Anchor{Type: candidate.kind, TS: selected}, nil
		}
	}
	return Anchor{}, fault.Value("Event has no verified exactT0,publicT1 orknown_to_us_at anchor")
}

func T0Pending(event record.Record, at time.Time) (bool, error) {
	start, verified, err := verifiedStart(event)
	if err != nil || !verified {
		return false, err
	}
	return !start.Time().Before(at), nil
}

func KnownAt(row record.Record) (time.Time, bool) {
	if row["evidence_mode"] == "HISTORICAL_RECONSTRUCTION" && record.Truthy(row["schedule_as_of"]) {
		if schedule, err := propagate(row, "schedule_as_of"); err == nil {
			if _, end, ok := schedule.Bounds(); ok {
				return end, true
			}
		}
		return firstTime(row, "observed_at", "schedule_as_of")
	}
	return firstTime(row, "observed_at", "captured_at")
}

func firstTime(row record.Record, fields ...string) (time.Time, bool) {
	for _, field := range fields {
		if value := row[field]; record.Truthy(value) {
			at, err := timeprec.ParseTime(value)
			return at, err == nil
		}
	}
	return time.Time{}, false
}

func verifiedStart(event record.Record) (timeprec.Timestamp, bool, error) {
	value := event["event_time"]
	precision, ok := event["event_time_prec"]
	if !ok {
		precision = event["event_time_precision"]
	}
	if nested, ok := value.(record.Record); ok {
		if declared, ok := nested["precision"]; ok {
			precision = declared
		} else if declared, ok := nested["prec"]; ok {
			precision = declared
		}
	}
	if !record.Truthy(value) || precision != timeprec.Exact || !record.Truthy(event["state_verified"]) {
		return timeprec.Timestamp{}, false, nil
	}
	selected, err := propagate(event, "event_time")
	if err != nil {
		return timeprec.Timestamp{}, false, err
	}
	return selected, selected.Value != nil && selected.Precision == timeprec.Exact, nil
}

func propagate(r record.Record, field string) (timeprec.Timestamp, error) {
	return timeprec.Propagate(r, field, timeprec.PropagateOptions{MissingReason: "INCOMPLETE"})
}
