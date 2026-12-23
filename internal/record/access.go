package record

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

func Str(r Record, key string) string {
	s, _ := r[key].(string)
	return s
}

func StrPtr(r Record, key string) *string {
	if s, ok := r[key].(string); ok {
		return &s
	}
	return nil
}

func Int(r Record, key string) (value int64, ok bool) {
	v, err := normalize(r[key])
	if err != nil {
		return 0, false
	}
	switch x := v.(type) {
	case json.Number:
		value, err = x.Int64()
		return value, err == nil
	case float64:
		if x != math.Trunc(x) || x < math.MinInt64 || x >= math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	}
	return 0, false
}

func Float(r Record, key string) (value float64, ok bool) {
	v, err := normalize(r[key])
	if err != nil {
		return 0, false
	}
	switch x := v.(type) {
	case json.Number:
		value, err = x.Float64()
		return value, err == nil
	case pydec.Dec:
		value, err = strconv.ParseFloat(x.String(), 64)
		return value, err == nil
	case float64:
		return x, true
	}
	return 0, false
}

func Bool(r Record, key string) (value, ok bool) {
	value, ok = r[key].(bool)
	return value, ok
}

func Map(r Record, key string) Record {
	m, _ := asRecord(r[key])
	return m
}

func asRecord(v any) (Record, bool) {
	switch x := v.(type) {
	case Record:
		return x, true
	case Object:
		return x.Record(), true
	}
	return nil, false
}

func List(r Record, key string) []any {
	switch x := r[key].(type) {
	case nil, string:
		return nil
	case []any:
		return x
	default:
		v, _ := normalize(x)
		list, _ := v.([]any)
		return list
	}
}

func Strings(r Record, key string) []string {
	var out []string
	for _, item := range List(r, key) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func Path(r Record, path ...string) any {
	var current any = r
	for _, key := range path {
		switch x := current.(type) {
		case Record:
			current = x[key]
		case Object:
			current, _ = x.Get(key)
		default:
			return nil
		}
	}
	return current
}

func Truthy(v any) bool {
	v, err := normalize(v)
	if err != nil {
		return true
	}
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		return x != "0"
	case float64:
		return x != 0
	case pydec.Dec:
		return !x.IsZero()
	case []any:
		return len(x) > 0
	case Record:
		return len(x) > 0
	case Object:
		return len(x) > 0
	}
	return true
}

func PyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case pydec.Dec:
		return x.String()
	case time.Time:
		x = x.UTC()
		if x.Nanosecond()/1000 == 0 {
			return x.Format("2006-01-02 15:04:05+00:00")
		}
		return x.Format("2006-01-02 15:04:05.000000+00:00")
	}
	return pyrepr.Value(v)
}

func Equal(a, b any) bool {
	a, errA := normalize(a)
	b, errB := normalize(b)
	if errA != nil || errB != nil {
		return false
	}
	if x, ok := numeric(a); ok {
		y, ok := numeric(b)
		return ok && equalNumbers(x, y)
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	x, okA := asRecord(a)
	y, okB := asRecord(b)
	if !okA || !okB || len(x) != len(y) {
		return false
	}
	for key, value := range x {
		other, ok := y[key]
		if !ok || !Equal(value, other) {
			return false
		}
	}
	return true
}

func numeric(v any) (any, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return json.Number("1"), true
		}
		return json.Number("0"), true
	case json.Number, float64, pydec.Dec:
		return v, true
	}
	return nil, false
}

func equalNumbers(a, b any) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok {
			return x == y
		}
	}
	left, okA := exactDigits(a)
	right, okB := exactDigits(b)
	return okA && okB && left == right
}

const exactFloatDigits = 800

type scaledDigits struct {
	digits   string
	exponent int
}

func exactDigits(v any) (scaledDigits, bool) {
	text := ""
	switch x := v.(type) {
	case json.Number:
		text = string(x)
	case pydec.Dec:
		text = x.String()
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return scaledDigits{}, false
		}
		text = strconv.FormatFloat(x, 'e', exactFloatDigits, 64)
	}
	mantissa, power, _ := strings.Cut(strings.ToLower(text), "e")
	exponent, _ := strconv.Atoi(power)
	whole, fraction, _ := strings.Cut(mantissa, ".")
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	digits := strings.TrimLeft(whole+fraction, "0")
	exponent -= len(fraction)
	trimmed := strings.TrimRight(digits, "0")
	if trimmed == "" {
		return scaledDigits{}, true
	}
	return scaledDigits{digits: sign + trimmed, exponent: exponent + len(digits) - len(trimmed)}, true
}
