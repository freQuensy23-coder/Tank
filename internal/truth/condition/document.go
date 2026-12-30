package condition

import (
	"github.com/freQuensy23-coder/Tank/internal/record"
)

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
