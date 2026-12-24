package cli

import (
	"encoding/json"
	"errors"
	"io/fs"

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
	text, err := record.Dumps(plain, style)
	if err != nil {
		return err
	}
	_, err = p.stdout.Write(append(text, '\n'))
	return err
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
