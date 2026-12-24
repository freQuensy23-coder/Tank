package compare

import (
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	Parsed      = "parsed"
	Routing     = "routing"
	Truths      = "truths"
	Decisions   = "decisions"
	Cards       = "cards"
	ToolResults = "tool_results"
	Watches     = "watches"
	Calls       = "calls"
	OpsCards    = "ops_cards"
	Telegram    = "telegram"
)

type list struct {
	name  string
	level int
	keys  []string
}

func lists() []list {
	return []list{
		{Parsed, 1, []string{"source_id", "external_id"}},
		{Routing, 2, []string{"source_id", "external_id"}},
		{Truths, 3, []string{"token_id", "cutoff"}},
		{Decisions, 4, []string{"feed", "token_id", "cutoff"}},
		{Cards, 5, []string{"version"}},
		{ToolResults, 6, []string{"n", "tool"}},
		{Watches, 7, []string{"token_id", "origin", "role", "text", "created_at"}},
		{Calls, 7, []string{"token_id", "opened_at"}},
		{OpsCards, 8, []string{"source_id", "external_id"}},
		{Telegram, 5, []string{"n"}},
	}
}

type Document struct {
	rows map[string][]record.Record
}

func NewDocument() *Document { return &Document{rows: map[string][]record.Record{}} }

func (d *Document) Add(name string, row record.Record) error {
	value, err := record.Jsonable(row)
	if err != nil {
		return err
	}
	text, err := record.Canonical(value)
	if err != nil {
		return err
	}
	plain, err := record.DecodeRecord([]byte(text))
	if err != nil {
		return err
	}
	d.rows[name] = append(d.rows[name], plain)
	return nil
}

func (d *Document) Rows(name string) []record.Record { return d.rows[name] }

func (d *Document) MarshalJSON() ([]byte, error) {
	out := record.Record{}
	for _, l := range lists() {
		rows := make([]any, len(d.rows[l.name]))
		for i, row := range d.rows[l.name] {
			rows[i] = row
		}
		out[l.name] = rows
	}
	return record.Dumps(out, record.CanonicalStyle)
}

func ParseDocument(raw []byte) (*Document, error) {
	given, err := record.DecodeRecord(raw)
	if err != nil {
		return nil, err
	}
	d, known := NewDocument(), map[string]bool{}
	for _, l := range lists() {
		known[l.name] = true
		if given[l.name] == nil {
			continue
		}
		rows, ok := given[l.name].([]any)
		if !ok {
			return nil, fault.Value("The list %s of a result document is not a list", l.name)
		}
		for _, value := range rows {
			row, ok := value.(record.Record)
			if !ok {
				return nil, fault.Value("An entry of %s in a result document is not an object", l.name)
			}
			d.rows[l.name] = append(d.rows[l.name], row)
		}
	}
	for name := range given {
		if !known[name] {
			return nil, fault.Value("A result document has an unknown list %s", name)
		}
	}
	return d, nil
}

func Merge(documents ...*Document) *Document {
	whole := NewDocument()
	for _, d := range documents {
		for name, rows := range d.rows {
			whole.rows[name] = append(whole.rows[name], rows...)
		}
	}
	return whole
}

func (l list) label(row record.Record, seen map[string]int) string {
	text := ""
	for i, key := range l.keys {
		if i > 0 {
			text += " "
		}
		text += record.PyStr(row[key])
	}
	seen[text]++
	if n := seen[text]; n > 1 {
		text += " #" + strconv.Itoa(n)
	}
	return text
}
