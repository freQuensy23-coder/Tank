package render

import (
	"maps"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

var temporal = []string{
	"received_ts", "exchange_ts", "open_time", "minute_start", "as_of", "settlement_time", "funding_time", "public_at",
	"known_to_us_at", "ts", "start", "end", "cutoff", "requested_cutoff", "assembled_at", "observed_at", "observed_through",
	"started_at", "finished_at", "latest_observed_at", "end_observed_at", "start_observed_at", "entry_price_observed_at",
	"price_observed_at", "funding_start_observed_at", "funding_settled_last_observed_at", "funding_estimate_observed_at",
	"rv24_observed_cutoff", "event_public_at",
}

type companions struct {
	snapshot       record.Record
	cutoff, anchor timeprec.Timestamp
	primary        string
}

func Companions(document, snapshot record.Record, primary string) error {
	c := companions{snapshot: snapshot, primary: primary}
	var err error
	if c.declared("cutoff") {
		c.cutoff, err = c.of(snapshot, "cutoff")
	} else {
		at, parseErr := timeprec.ParseTime(snapshot["cutoff"])
		c.cutoff, err = timeprec.ExactAt(at), parseErr
	}
	if err != nil {
		return err
	}
	if c.anchor, err = c.of(record.Map(snapshot, "anchor"), "ts"); err != nil {
		return err
	}
	return c.walk(document, "")
}

func (c companions) declared(field string) bool {
	_, prec := c.snapshot[field+"_prec"]
	_, precision := c.snapshot[field+"_precision"]
	return prec || precision
}

func (companions) of(row record.Record, field string) (timeprec.Timestamp, error) {
	return timeprec.Propagate(row, field, timeprec.PropagateOptions{})
}

func (c companions) walk(value any, path string) error {
	switch x := value.(type) {
	case []any:
		for _, item := range x {
			if err := c.walk(item, path); err != nil {
				return err
			}
		}
	case record.Record:
		for _, key := range slices.Sorted(maps.Keys(x)) {
			if err := c.field(x, key, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c companions) field(row record.Record, key, path string) error {
	child := row[key]
	text, isText := child.(string)
	if slices.Contains(temporal, key) && (child == nil || isText) {
		stamp, err := c.stamp(row, key, text, isText, path)
		if err != nil {
			return err
		}
		stamp.Into(row, key)
		return nil
	}
	if path != "" {
		key = path + "." + key
	}
	return c.walk(child, key)
}

func (c companions) stamp(row record.Record, key, text string, given bool, path string) (timeprec.Timestamp, error) {
	switch {
	case given && isBound(row, key, path):
		return c.bound(row, key, text, path)
	case path == "relative.anchor" && key == "ts":
		return c.anchor, nil
	case path == "" && (key == "assembled_at" || key == "event_public_at"):
		return c.of(c.snapshot, key)
	}
	return c.of(row, key)
}

func isBound(row record.Record, key, path string) bool {
	switch key {
	case "cutoff", "requested_cutoff":
		return true
	case "start", "end":
		_, windowed := row["window"]
		return windowed || strings.Contains(path, ".windows.") || strings.HasSuffix(path, "pre_event_runup") || strings.HasSuffix(path, "lead_lag")
	}
	return false
}

func (c companions) bound(row record.Record, key, text, path string) (timeprec.Timestamp, error) {
	if key == "requested_cutoff" && c.declared(key) {
		return c.of(c.snapshot, key)
	}
	base := c.cutoff
	if key == "start" && (strings.HasSuffix(path, "pre_event_runup") || strings.HasSuffix(path, ".EVENT") ||
		row["window"] == model.Event || path == "analysis_window" && c.primary == model.Event) {
		base = c.anchor
	}
	if base.Value == nil {
		return c.of(record.Record{key: text}, key)
	}
	at, err := timeprec.ParseTime(text)
	if err != nil {
		return timeprec.Timestamp{}, err
	}
	return base.Offset(at.Sub(*base.Value)), nil
}
