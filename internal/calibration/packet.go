package calibration

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	PacketError fault.Kind = "CalibrationError"

	defaultWindowDays = 3.0
	day               = 24 * time.Hour
)

type candidate struct {
	eventID string
	score   float64
}

type item struct {
	document   record.Object
	source     record.Record
	id         string
	eventID    string
	sourceID   string
	at         time.Time
	index      int
	relevant   bool
	filtered   bool
	routed     bool
	expected   string
	cross      bool
	score      float64
	candidates []candidate
}

type packet struct {
	datasetID any
	items     []*item
	events    map[string]record.Record
	window    time.Duration
}

type opened struct {
	knownAt, lastAt time.Time
	sources         []string
}

func refuse(format string, args ...any) error {
	return fault.Wrap(PacketError, nil, format, args...)
}

func loadPacket(raw []byte, policy contracts.SourcePolicy) (*packet, error) {
	decoded, err := record.DecodeOrdered(raw)
	if err != nil {
		return nil, err
	}
	frame, _ := decoded.(record.Object)
	fields := frame.Record()
	complete := fields["status"] == "FROZEN"
	for _, key := range []string{"dataset_id", "labeler", "labeled_at", "items", "events"} {
		complete = complete && record.Truthy(fields[key])
	}
	if !complete {
		return nil, refuse("Require a FROZEN labeled packet with dataset_id, labeler, labeled_at, items, events")
	}
	p := &packet{datasetID: fields["dataset_id"], events: map[string]record.Record{}, window: windowOf(fields)}
	for _, value := range record.List(fields, "events") {
		event := plain(value)
		id := record.Str(event, "event_id")
		if _, repeated := p.events[id]; id == "" || repeated || !record.Truthy(event["statement"]) {
			return nil, refuse("Events need unique event_id and a statement")
		}
		p.events[id] = event
	}
	if err := p.readItems(record.List(fields, "items"), policy); err != nil {
		return nil, err
	}
	return p, p.replay()
}

func windowOf(fields record.Record) time.Duration {
	days := defaultWindowDays
	if given, numeric := record.Float(fields, "routing_window_days"); numeric {
		days = given
	}
	return time.Duration(days * float64(day))
}

func plain(value any) record.Record {
	found, _ := deep(value).(record.Record)
	return found
}

func deep(value any) any {
	switch found := value.(type) {
	case record.Object:
		document := make(record.Record, len(found))
		for _, field := range found {
			document[field.Key] = deep(field.Value)
		}
		return document
	case []any:
		list := make([]any, len(found))
		for i, one := range found {
			list[i] = deep(one)
		}
		return list
	}
	return value
}

func (p *packet) readItems(values []any, policy contracts.SourcePolicy) error {
	seen := map[string]bool{}
	for index, value := range values {
		document, _ := value.(record.Object)
		row := plain(value)
		found := &item{document: slices.Clone(document), source: record.Map(row, "source_item"), id: record.Str(row, "item_id"), index: index}
		var err error
		if found.at, err = timeprec.ParseTime(row["clock"]); err != nil {
			return err
		}
		if found.id == "" || seen[found.id] || found.source["item_id"] != found.id {
			return refuse("Items need unique item_id matching source_item")
		}
		seen[found.id] = true
		var labeled bool
		if found.relevant, labeled = row["relevant"].(bool); !labeled {
			return refuse("%s: historical clock and boolean relevant label required", found.id)
		}
		if !record.Truthy(found.source["title"]) && !record.Truthy(found.source["text"]) && !record.Truthy(found.source["body"]) {
			return refuse("%s: original item text required", found.id)
		}
		filtered, unknown := filteredBy(policy, found.source)
		if unknown != nil && !found.relevant {
			return unknown
		}
		found.routed = found.relevant || !filtered
		if row["event_id"] != nil {
			found.eventID = record.Str(row, "event_id")
			if _, listed := p.events[found.eventID]; !found.routed || !listed {
				return refuse("%s: only routed items (crypto or ALWAYS) carry a known event_id", found.id)
			}
		}
		if unknown != nil {
			return unknown
		}
		found.filtered = filtered
		var sourced bool
		if found.sourceID, sourced = row["source_id"].(string); !sourced {
			return fault.Key("source_id")
		}
		p.items = append(p.items, found)
	}
	slices.SortStableFunc(p.items, func(a, b *item) int { return a.at.Compare(b.at) })
	return nil
}

func filteredBy(policy contracts.SourcePolicy, source record.Record) (bool, error) {
	id := record.Str(source, "source_id")
	if len(id) != 3 || id < "S01" || id > "S34" || id[2] < '0' || id[2] > '9' {
		return false, refuse("%s: source outside S01–S34", record.PyStr(source["item_id"]))
	}
	return policy.IsFiltered(id, record.Str(source, "subtype"), record.Str(source, "author_role")), nil
}

func (p *packet) replay() error {
	history := map[string]*opened{}
	for _, row := range p.items {
		if row.eventID == "" {
			continue
		}
		previous := history[row.eventID]
		if previous == nil {
			history[row.eventID] = &opened{knownAt: row.at, lastAt: row.at, sources: []string{row.sourceID}}
			continue
		}
		if row.at.Sub(previous.lastAt) > p.window {
			return refuse("%s: joins %s after the routing window (FR-E-02)", row.id, row.eventID)
		}
		row.expected = row.eventID
		row.cross = !slices.Contains(previous.sources, row.sourceID)
		previous.lastAt = row.at
		previous.sources = append(previous.sources, row.sourceID)
	}
	for id, event := range history {
		p.events[id]["known_to_us_at"] = timeprec.ISO(event.knownAt)
	}
	return nil
}

func (i *item) scored() record.Object {
	var expected, cross any
	if i.expected != "" {
		expected, cross = i.expected, i.cross
	}
	found := make([]any, len(i.candidates))
	for n, c := range i.candidates {
		found[n] = record.Object{{Key: "event_id", Value: c.eventID}, {Key: "score", Value: c.score}}
	}
	document := i.document.Set("index", i.index).Set("at", timeprec.ISO(i.at)).Set("filtered", i.filtered).Set("routed", i.routed)
	document = document.Set("expected_event_id", expected).Set("cross_source_repeat", cross)
	document = document.Set("filter_score", i.score).Set("candidates", found)
	return slices.DeleteFunc(document, func(field record.Field) bool {
		return field.Key == "source_item" || field.Key == "candidate_ids"
	})
}
