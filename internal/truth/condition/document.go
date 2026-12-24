package condition

import (
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func documentOf(v any) (record.Record, error) {
	document, err := model.Document(v)
	if err != nil {
		return nil, err
	}
	return Records(document).(record.Record), nil
}

func Records(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = Records(x[i])
		}
	case record.Object:
		return Records(x.Record())
	case record.Record:
		for key, value := range x {
			x[key] = Records(value)
		}
	}
	return v
}

func without(document record.Record, fields ...string) {
	for _, name := range fields {
		delete(document, name)
	}
}
