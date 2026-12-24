package sessionimport

import (
	"encoding/json"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

type cleaner struct{ secrets *redact.Set }

func (c cleaner) text(value string) string { return c.secrets.Text(value) }

func (c cleaner) arguments(raw json.RawMessage, builtin bool) (string, error) {
	given, err := record.DecodeOrdered(raw)
	if err != nil {
		return "", err
	}
	if _, ok := given.(record.Object); !ok {
		return "", fault.Value("Tool arguments must be an object")
	}
	switch {
	case !builtin:
		if shown, reason := c.secrets.Arguments(given); reason != "" {
			given = shown
		}
	case c.holds(given):
		given = c.secrets.Value(given)
	}
	text, err := record.Dumps(given, record.Style{})
	return string(text), err
}

func (c cleaner) holds(value any) bool {
	switch value := value.(type) {
	case string:
		return c.secrets.Contains(value)
	case []any:
		return slices.ContainsFunc(value, c.holds)
	case record.Object:
		return slices.ContainsFunc(value, func(f record.Field) bool { return c.holds(f.Value) })
	}
	return false
}
