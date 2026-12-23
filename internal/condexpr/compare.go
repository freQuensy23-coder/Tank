package condexpr

import (
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	exactStrictMajority = "EXACT_STRICT_MAJORITY"
	invalidOperation    = fault.Kind("InvalidOperation")
)

func Compare(actual any, op string, target any) (bool, error) {
	if actual == nil {
		return false, nil
	}
	if fields, err := object(actual); err == nil && fields["kind"] == exactStrictMajority {
		if op == ">" {
			half, err := equalsHalf(target)
			if err != nil {
				return false, err
			}
			if half {
				majority, ok := fields["strict_majority"]
				if !ok {
					return false, fault.Key("strict_majority")
				}
				return majority == true, nil
			}
		}
		if actual = fields["value"]; actual == nil {
			return false, nil
		}
	}
	switch op {
	case ">", ">=", "<", "<=":
		return ordered(actual, op, target), nil
	case "==":
		return same(actual, target), nil
	case "!=":
		return !same(actual, target), nil
	case "in":
		options, err := members(target)
		if err != nil {
			return false, err
		}
		for _, option := range options {
			if same(actual, option) {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fault.Value("Unsupported watch operator: %s", op)
}

func equalsHalf(target any) (bool, error) {
	n := numberOf(target)
	switch n.kind {
	case invalid:
		return false, fault.Wrap(invalidOperation, nil, "[<class 'decimal.ConversionSyntax'>]")
	case unrepresentable, signalingNaN:
		return false, fault.Wrap(invalidOperation, nil, "[<class 'decimal.InvalidOperation'>]")
	case finite:
		return compareNumbers(n, parseNumber("0.5")) == 0, nil
	}
	return false, nil
}

func ordered(actual any, op string, target any) bool {
	a, b := numberOf(actual), numberOf(target)
	if a.kind != finite || b.kind != finite {
		return false
	}
	order := compareNumbers(a, b)
	switch op {
	case ">":
		return order > 0
	case ">=":
		return order >= 0
	case "<":
		return order < 0
	}
	return order <= 0
}

func same(actual, target any) bool {
	left, leftBool := actual.(bool)
	right, rightBool := target.(bool)
	if leftBool || rightBool {
		return leftBool && rightBool && left == right
	}
	a, b := numberOf(actual), numberOf(target)
	if a.kind == finite && b.kind == finite {
		return compareNumbers(a, b) == 0
	}
	return record.Equal(actual, target)
}

func numberOf(v any) number {
	switch x := v.(type) {
	case nil, bool, []any, []string, record.Record, record.Object:
		return number{}
	case string:
		return parseNumber(x)
	}
	return parseNumber(record.PyStr(v))
}

func members(target any) ([]any, error) {
	switch x := target.(type) {
	case []any:
		return x, nil
	case []string:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = item
		}
		return out, nil
	case string:
		var out []any
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	case record.Record:
		var out []any
		for key := range x {
			out = append(out, key)
		}
		return out, nil
	case record.Object:
		var out []any
		for _, field := range x {
			out = append(out, field.Key)
		}
		return out, nil
	}
	return nil, fault.Type("'%s' object is not iterable", typeName(target))
}
