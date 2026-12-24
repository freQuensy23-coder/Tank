package result

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Document struct {
	Items       []record.Record
	Events      []record.Record
	Analyses    []record.Record
	Cards       []record.Record
	Watches     []record.Record
	Calls       []record.Record
	ToolResults []record.Record
}

type section struct {
	name string
	rows *[]record.Record
}

func (d *Document) sections() []section {
	return []section{
		{"items", &d.Items}, {"events", &d.Events}, {"analyses", &d.Analyses}, {"cards", &d.Cards},
		{"watches", &d.Watches}, {"calls", &d.Calls}, {"tool_results", &d.ToolResults},
	}
}

func (d *Document) Record() record.Record {
	out := record.Record{}
	for _, s := range d.sections() {
		rows := make([]any, len(*s.rows))
		for i, row := range *s.rows {
			rows[i] = row
		}
		out[s.name] = rows
	}
	return out
}

func (d *Document) MarshalJSON() ([]byte, error) {
	return record.Dumps(d.Record(), record.CanonicalStyle)
}

func FromRecord(given record.Record) (*Document, error) {
	d := &Document{}
	known := map[string]bool{}
	for _, s := range d.sections() {
		known[s.name] = true
		rows, ok := given[s.name].([]any)
		if !ok {
			return nil, fault.Value("The result document has no list %s", s.name)
		}
		for _, row := range rows {
			entry, ok := row.(record.Record)
			if !ok {
				return nil, fault.Value("An entry of %s in the result document is not an object", s.name)
			}
			*s.rows = append(*s.rows, entry)
		}
	}
	for name := range given {
		if !known[name] {
			return nil, fault.Value("The result document has an unknown list %s", name)
		}
	}
	return d, nil
}

func Parse(raw []byte) (*Document, error) {
	given, err := record.DecodeRecord(raw)
	if err != nil {
		return nil, err
	}
	return FromRecord(given)
}

func plain(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return record.Decode(raw)
}
