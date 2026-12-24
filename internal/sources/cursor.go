package sources

import (
	"encoding/json"
	"maps"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type cursor struct {
	fields record.Record
}

func readCursor(raw json.RawMessage) (cursor, error) {
	if len(raw) == 0 {
		return cursor{record.Record{}}, nil
	}
	fields, err := record.DecodeRecord(raw)
	if fields == nil {
		fields = record.Record{}
	}
	return cursor{fields}, err
}

func (c cursor) text(name string) string {
	if value := c.fields[name]; value != nil {
		return record.PyStr(value)
	}
	return ""
}

func (c cursor) etag() string     { return c.text("etag") }
func (c cursor) modified() string { return c.text("last_modified") }
func (c cursor) boundary() string { return c.text("boundary") }

func (c cursor) proposals() []string { return record.Strings(c.fields, "pending_proposals") }

func (c cursor) instruments() record.Record { return record.Map(c.fields, "instruments") }

func (c cursor) accounts() map[string]string {
	found := map[string]string{}
	for name, value := range record.Map(c.fields, "accounts") {
		if value != nil {
			found[name] = record.PyStr(value)
		}
	}
	return found
}

func (c cursor) with(name string, value any) cursor {
	fields := maps.Clone(c.fields)
	delete(fields, name)
	if text, isText := value.(string); value != nil && (!isText || text != "") {
		fields[name] = value
	}
	return cursor{fields}
}

func (c cursor) validated(found *document) cursor {
	return c.with("etag", found.etag).with("last_modified", found.modified)
}

func (c cursor) unvalidated() cursor { return c.with("etag", nil).with("last_modified", nil) }

func (c cursor) changed(from cursor) (json.RawMessage, error) {
	if record.Equal(c.fields, from.fields) {
		return nil, nil
	}
	return record.Dumps(c.fields, record.CanonicalStyle)
}
