package eventtools

import "github.com/freQuensy23-coder/Tank/internal/record"

func Fit(value any, limit int) (any, error) { return fit(value, limit) }

func (d *Dispatcher) Failure(err error) record.Record {
	f := d.failureOf(err)
	shown := f.object()["error"].(record.Record)
	shown["status"] = string(f.status)
	return shown
}
