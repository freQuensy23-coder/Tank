package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (p *program) show(value any, failed error) error {
	if value == nil {
		return failed
	}
	return errors.Join(failed, p.print(value))
}

func (p *program) print(value any) error {
	switch value.(type) {
	case record.Record, record.Object, []record.Record, []any:
	default:
		encoder := json.NewEncoder(p.stdout)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}
	plain, err := record.Jsonable(value)
	if err != nil {
		return err
	}
	style := record.FileStyle
	style.AllowNaN = true
	text, err := record.Dumps(ordered(plain), style)
	if err != nil {
		return err
	}
	_, err = p.stdout.Write(append(text, '\n'))
	return err
}

func ordered(value any) any {
	switch v := value.(type) {
	case record.Record:
		made := make(record.Object, 0, len(v))
		for _, key := range slices.Sorted(maps.Keys(v)) {
			made = append(made, record.Field{Key: key, Value: ordered(v[key])})
		}
		return made
	case record.Object:
		made := make(record.Object, len(v))
		for i, field := range v {
			made[i] = record.Field{Key: field.Key, Value: ordered(field.Value)}
		}
		return made
	case []any:
		made := make([]any, len(v))
		for i, one := range v {
			made[i] = ordered(one)
		}
		return made
	}
	return value
}

func failure(err error) string {
	var refusal *pg.Refusal
	if errors.As(err, &refusal) {
		return refusal.Error()
	}
	kind := fault.KindOf(err)
	if text, ok := fault.SafeText(err); ok && kind != string(fault.KeyError) {
		return text
	}
	var path *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		kind = string(fault.FileNotFoundError)
	case errors.As(err, &path):
		kind = string(fault.OSError)
	}
	return "Operation failed: " + kind + "; check database connectivity and operator logs"
}
