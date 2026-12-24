package supply

import (
	"cmp"
	"encoding/json"
	"math/big"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func need(r record.Record, key string) (any, error) {
	value, found := r[key]
	if !found {
		return nil, fault.Key(key)
	}
	return value, nil
}

func object(value any) (record.Record, error) {
	if r, ok := value.(record.Record); ok {
		return r, nil
	}
	return nil, fault.Type("'%s' object has no attribute 'get'", typeName(value))
}

func typeName(value any) string {
	switch x := value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case []any:
		return "list"
	case json.Number:
		return "int"
	case pydec.Dec:
		return "decimal.Decimal"
	default:
		_ = x
		return "dict"
	}
}

func textOf(r record.Record, key string) (string, error) {
	value, err := need(r, key)
	if err != nil {
		return "", err
	}
	text, ok := value.(string)
	if !ok {
		return "", fault.Type("'%s' object has no attribute 'lower'", typeName(value))
	}
	return text, nil
}

func number(value any) (pydec.Dec, error) { return num.FromAny(value) }

func add(a, b pydec.Dec) pydec.Dec { return pydec.Add(a, b, pydec.Precise) }

func divide(a, b pydec.Dec) (pydec.Dec, error) { return pydec.Div(a, b, pydec.Precise) }

func tenTo(power int) (pydec.Dec, error) {
	if power < pydec.Precise {
		return pydec.Parse("1" + strings.Repeat("0", max(power, 0)))
	}
	return pydec.Parse("1" + strings.Repeat("0", pydec.Precise-1) + "E+" + big.NewInt(int64(power-pydec.Precise+1)).String())
}

func integer(text string, base int) (int, error) {
	digits := strings.TrimSpace(text)
	if base == 16 {
		digits = strings.TrimPrefix(digits, "0x")
	}
	value, ok := new(big.Int).SetString(digits, base)
	if !ok {
		return 0, fault.Value("invalid literal for int() with base %d: %s", base, pyrepr.String(text))
	}
	if !value.IsInt64() {
		return -1, nil
	}
	return int(value.Int64()), nil
}

func instant(r record.Record, key string) (time.Time, error) {
	value, err := need(r, key)
	if err != nil {
		return time.Time{}, err
	}
	return timeprec.ParseTime(value)
}

func compareStamps(a, b any) int {
	left, leftErr := number(a)
	right, rightErr := number(b)
	if leftErr == nil && rightErr == nil {
		return left.Cmp(right)
	}
	return cmp.Compare(record.PyStr(a), record.PyStr(b))
}

func sinceOrNewest[T any](points []T, at time.Time, when func(T) (time.Time, error)) []T {
	first, newest := at.Add(-seriesReach), -1
	var newestAt time.Time
	kept := []T{}
	reached := false
	for i, point := range points {
		moment, err := when(point)
		if err != nil {
			kept = append(kept, point)
			continue
		}
		if !moment.Before(first) {
			kept, reached = append(kept, point), true
		} else if newest < 0 || !moment.Before(newestAt) {
			newest, newestAt = i, moment
		}
	}
	if !reached && newest >= 0 {
		kept = append(kept, points[newest])
	}
	return kept
}
