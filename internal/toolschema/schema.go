package toolschema

import (
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Schema struct {
	types      []string
	enum       []any
	hasEnum    bool
	anyOf      []*Schema
	properties map[string]*Schema
	required   []string
	closed     bool
	items      *Schema
	pattern    string
	matches    *regexp.Regexp
	limits     map[string]any
}

func Parse(raw []byte) (*Schema, error) {
	decoded, err := record.DecodeRecord(raw)
	if err != nil {
		return nil, err
	}
	return build(decoded)
}

func build(source record.Record) (*Schema, error) {
	s := &Schema{
		required:   record.Strings(source, "required"),
		closed:     source["additionalProperties"] == false,
		properties: map[string]*Schema{},
		limits:     map[string]any{},
	}
	switch declared := source["type"].(type) {
	case string:
		s.types = []string{declared}
	case []any:
		s.types = record.Strings(source, "type")
	}
	for _, name := range s.types {
		if !slices.Contains([]string{"object", "array", "string", "boolean", "integer", "number", "null"}, name) {
			return nil, fault.Config("Unknown type in a tool schema: %s", name)
		}
	}
	if _, ok := source["enum"]; ok {
		s.enum, s.hasEnum = record.List(source, "enum"), true
	}
	for _, name := range []string{"minLength", "maxLength", "minItems", "minimum", "maximum", "exclusiveMinimum"} {
		if limit, ok := source[name]; ok {
			s.limits[name] = limit
		}
	}
	return s, s.nested(source)
}

func (s *Schema) nested(source record.Record) error {
	var err error
	for name, property := range record.Map(source, "properties") {
		if s.properties[name], err = child(property); err != nil {
			return err
		}
	}
	for _, option := range record.List(source, "anyOf") {
		form, err := child(option)
		if err != nil {
			return err
		}
		s.anyOf = append(s.anyOf, form)
	}
	if items, ok := source["items"]; ok {
		if s.items, err = child(items); err != nil {
			return err
		}
	}
	if s.pattern = record.Str(source, "pattern"); s.pattern != "" {
		s.matches, err = compile(s.pattern)
	}
	return err
}

func child(v any) (*Schema, error) {
	source, ok := v.(record.Record)
	if !ok {
		return nil, fault.Config("A tool schema must be an object")
	}
	return build(source)
}

func compile(pattern string) (*regexp.Regexp, error) {
	var out strings.Builder
	class := false
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\' && i+1 < len(pattern):
			i++
			switch next := pattern[i]; {
			case next == 'S' && !class:
				out.WriteString(`[^\s\x{0b}\x{1c}-\x{1f}\x{85}\p{Z}]`)
			case strings.IndexByte("sSdDwWbBAZ", next) >= 0:
				return nil, fault.Config("Unsupported pattern in a tool schema: %s", pattern)
			default:
				out.WriteByte('\\')
				out.WriteByte(next)
			}
		case c == '[' && !class, c == ']' && class:
			class = !class
			out.WriteByte(c)
		case c == '$' && !class:
			out.WriteString(`(?:\n?\z)`)
		default:
			out.WriteByte(c)
		}
	}
	compiled, err := regexp.Compile(out.String())
	if err != nil {
		return nil, fault.Wrap(fault.ConfigurationError, err, "Unsupported pattern in a tool schema: %s", pattern)
	}
	return compiled, nil
}

func fields(v any) (record.Object, bool) {
	switch x := v.(type) {
	case record.Object:
		return x, true
	case record.Record:
		out := make(record.Object, 0, len(x))
		for key, value := range x {
			out = append(out, record.Field{Key: key, Value: value})
		}
		slices.SortFunc(out, func(a, b record.Field) int { return strings.Compare(a.Key, b.Key) })
		return out, true
	}
	return nil, false
}

func (s *Schema) AbsentOptionals(v any) any {
	if s == nil {
		return v
	}
	if list, ok := v.([]any); ok {
		kept := make([]any, len(list))
		for i, item := range list {
			kept[i] = s.items.AbsentOptionals(item)
		}
		return kept
	}
	object, ok := fields(v)
	if !ok {
		return v
	}
	kept := record.Object{}
	for _, field := range object {
		property, declared := s.properties[field.Key]
		if declared && !slices.Contains(s.required, field.Key) && (field.Value == nil || field.Value == "") {
			continue
		}
		kept = append(kept, record.Field{Key: field.Key, Value: property.AbsentOptionals(field.Value)})
	}
	return kept
}

func (s *Schema) OldReference(v any, replaced map[string]string) (path, field string, found bool) {
	return s.oldReference(v, replaced, "$")
}

func (s *Schema) oldReference(v any, replaced map[string]string, path string) (at, field string, found bool) {
	if s == nil {
		return "", "", false
	}
	if list, ok := v.([]any); ok {
		for i, item := range list {
			if at, field, found = s.items.oldReference(item, replaced, index(path, i)); found {
				return at, field, true
			}
		}
		return "", "", false
	}
	object, _ := fields(v)
	for _, given := range object {
		property := s.property(given.Key)
		if property == nil {
			if field, found = replaced[given.Key]; found {
				return path + "." + given.Key, field, true
			}
			continue
		}
		if at, field, found = property.oldReference(given.Value, replaced, path+"."+given.Key); found {
			return at, field, true
		}
	}
	return "", "", false
}

func (s *Schema) property(name string) *Schema {
	for _, option := range slices.Backward(s.anyOf) {
		if property := option.properties[name]; property != nil {
			return property
		}
	}
	return s.properties[name]
}
