package toolschema

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (s *Schema) Skeleton() any { return s.skeleton(false) }

func (s *Schema) skeleton(filled bool) any {
	if s == nil {
		return "<string>"
	}
	null := func(v any) bool { return v == nil }
	kinds := s.types
	if filled {
		kinds = slices.DeleteFunc(slices.Clone(kinds), func(kind string) bool { return kind == "null" })
	}
	has := func(kind string) bool { return slices.Contains(kinds, kind) }
	switch {
	case s.hasEnum:
		values := s.enum
		if filled {
			values = slices.DeleteFunc(slices.Clone(values), null)
		}
		if slices.ContainsFunc(values, null) && len(values) > 1 {
			return nil
		}
		names := make([]string, len(values))
		for i, value := range values {
			names[i] = record.PyStr(value)
		}
		return "<" + strings.Join(names, "|") + ">"
	case has("null"):
		return nil
	case has("object"), len(s.properties) > 0:
		return s.objectSkeleton()
	case has("array"):
		if s.items == nil || s.items.isEmpty() {
			return []any{}
		}
		return []any{s.items.skeleton(false)}
	case has("boolean"):
		return "<true|false>"
	case has("integer"), has("number"):
		return 0
	}
	if least, ok := s.limits["minLength"]; ok && record.Truthy(least) {
		return "<non-empty string>"
	}
	return "<string>"
}

func (s *Schema) objectSkeleton() record.Object {
	skeleton := record.Object{}
	for _, name := range s.required {
		skeleton = skeleton.Set(name, s.properties[name].skeleton(false))
	}
	if len(s.anyOf) > 0 {
		for _, name := range s.anyOf[0].required {
			if !slices.Contains(s.required, name) {
				skeleton = skeleton.Set(name, s.properties[name].skeleton(true))
			}
		}
	}
	return skeleton
}

func (s *Schema) isEmpty() bool {
	return len(s.types) == 0 && !s.hasEnum && len(s.properties) == 0 && len(s.anyOf) == 0 &&
		len(s.required) == 0 && len(s.limits) == 0 && s.matches == nil && s.items == nil && !s.closed
}
