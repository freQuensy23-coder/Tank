package toolschema

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (s *Schema) Validate(v any) error {
	if found := s.Violations(v); len(found) > 0 {
		return fault.Value("%s", strings.Join(found, "\n"))
	}
	return nil
}

func (s *Schema) Violations(v any) []string { return s.violations(v, "$") }

func (s *Schema) violations(v any, path string) []string {
	if s == nil {
		return nil
	}
	if len(s.types) > 0 && !slices.ContainsFunc(s.types, func(kind string) bool { return isKind(v, kind) }) {
		return []string{path + ": invalid type"}
	}
	var found []string
	report := func(format string, args ...any) { found = append(found, path+": "+fmt.Sprintf(format, args...)) }
	if s.hasEnum && !slices.ContainsFunc(s.enum, func(allowed any) bool { return record.Equal(v, allowed) }) {
		report("invalid enum; allowed: %s", pytext.Repr(s.enum))
	}
	if forms, matched := s.forms(v, path); !matched {
		report("matches none of the allowed forms: %s", forms)
	}
	switch x := v.(type) {
	case string:
		s.text(x, report)
	case []any:
		if least, ok := s.limits["minItems"]; ok && compare(len(x), least) < 0 {
			report("fewer than %s items", record.PyStr(least))
		}
		for i, item := range x {
			found = append(found, s.items.violations(item, index(path, i))...)
		}
		return found
	}
	if object, ok := fields(v); ok {
		return append(found, s.object(object, path)...)
	}
	if !isKind(v, "number") {
		return found
	}
	if least, ok := s.limits["exclusiveMinimum"]; ok && (record.Equal(v, least) || greater(least, v)) {
		report("must be greater than %s", record.PyStr(least))
	}
	if least, ok := s.limits["minimum"]; ok && greater(least, v) {
		report("violates minimum")
	}
	if most, ok := s.limits["maximum"]; ok && greater(v, most) {
		report("violates maximum")
	}
	return found
}

func (s *Schema) forms(v any, path string) (text string, matched bool) {
	if len(s.anyOf) == 0 {
		return "", true
	}
	forms := make([]string, len(s.anyOf))
	for i, option := range s.anyOf {
		found := option.violations(v, path)
		if len(found) == 0 {
			return "", true
		}
		for j := range found {
			found[j] = strings.TrimPrefix(found[j], path+": ")
		}
		forms[i] = strings.Join(found, "; ")
	}
	return strings.Join(forms, " | "), false
}

func (s *Schema) text(text string, report func(string, ...any)) {
	if s.matches != nil && !s.matches.MatchString(text) {
		report("does not match pattern %s", s.pattern)
	}
	length := pytext.Len(text)
	if least, ok := s.limits["minLength"]; ok && compare(length, least) < 0 {
		report("shorter than %s", record.PyStr(least))
	}
	if most, ok := s.limits["maxLength"]; ok && compare(length, most) > 0 {
		report("%d characters, at most %s", length, record.PyStr(most))
	}
}

func (s *Schema) object(object record.Object, path string) []string {
	var found, missing, unknown []string
	for _, name := range s.required {
		if _, given := object.Get(name); !given {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		found = append(found, path+": missing "+strings.Join(missing, ", "))
	}
	for _, field := range object {
		if s.closed && s.properties[field.Key] == nil {
			unknown = append(unknown, field.Key)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		found = append(found, path+": unknown fields "+pytext.Repr(unknown))
	}
	for _, field := range object {
		found = append(found, s.properties[field.Key].violations(field.Value, path+"."+field.Key)...)
	}
	return found
}

func index(path string, i int) string { return path + "[" + strconv.Itoa(i) + "]" }

func isKind(v any, kind string) bool {
	switch v.(type) {
	case nil:
		return kind == "null"
	case string:
		return kind == "string"
	case bool:
		return kind == "boolean"
	case []any:
		return kind == "array"
	case float64:
		return kind == "number"
	case json.Number:
		return kind == "number" || kind == "integer"
	}
	return kind == "object"
}

func compare(length int, limit any) int {
	return big.NewRat(int64(length), 1).Cmp(rational(limit))
}

func greater(a, b any) bool {
	x, y := rational(a), rational(b)
	if x == nil || y == nil {
		left, _ := record.Float(record.Record{"v": a}, "v")
		right, _ := record.Float(record.Record{"v": b}, "v")
		return left > right
	}
	return x.Cmp(y) > 0
}

func rational(v any) *big.Rat {
	switch x := v.(type) {
	case float64:
		return new(big.Rat).SetFloat64(x)
	case json.Number:
		value, _ := new(big.Rat).SetString(x.String())
		return value
	}
	return nil
}
