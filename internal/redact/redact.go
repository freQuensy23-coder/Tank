package redact

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const Mask = "[REDACTED]"

const space = `\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

var patterns = []struct {
	expr        *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(https?://api\.telegram\.org/bot)[^/` + space + `]+`), "${1}" + Mask},
	{regexp.MustCompile(`(?i)([?&](?:ap[iİı][-_]?key|access_token|token|password|secret)=)[^&` + space + `'"<>]*`), "${1}" + Mask},
	{regexp.MustCompile(`(?i)(Bearer[` + space + `]+)[A-Za-z0-9._~+/-]+`), "${1}" + Mask},
	{regexp.MustCompile(`([\p{L}\p{N}_]+://[^/:@` + space + `]+:)[^/@` + space + `]+(@)`), "${1}" + Mask + "${2}"},
}

type Set struct {
	mu    sync.RWMutex
	known map[string]struct{}
}

func NewSet(secrets ...string) *Set {
	s := &Set{known: map[string]struct{}{}}
	s.Add(secrets...)
	return s
}

func (s *Set) Add(secrets ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known == nil {
		s.known = map[string]struct{}{}
	}
	for _, secret := range secrets {
		if secret != "" {
			s.known[secret] = struct{}{}
		}
	}
}

func (s *Set) list() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.known))
	for secret := range s.known {
		out = append(out, secret)
	}
	return out
}

func longestFirst(values []string) []string {
	slices.SortFunc(values, func(a, b string) int {
		if d := utf8.RuneCountInString(b) - utf8.RuneCountInString(a); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(values)
}

func (s *Set) Text(value string) string {
	return clean(value, longestFirst(s.list()))
}

func clean(value string, secrets []string) string {
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, Mask)
	}
	for _, pattern := range patterns {
		value = pattern.expr.ReplaceAllString(value, pattern.replacement)
	}
	return value
}

func (s *Set) Contains(value string) bool {
	for _, secret := range s.list() {
		if strings.Contains(value, secret) {
			return true
		}
	}
	return false
}

func (s *Set) Value(v any) any {
	secrets := longestFirst(s.list())
	return walk(v, func(text string) string { return clean(text, secrets) }, nil)
}

func walk(v any, text func(string) string, member func(key string, child any) (any, bool)) any {
	child := func(key string, value any) any {
		if member != nil {
			if replaced, ok := member(key, value); ok {
				return replaced
			}
		}
		return walk(value, text, member)
	}
	switch v := v.(type) {
	case string:
		return text(v)
	case record.Record:
		if v == nil {
			return v
		}
		out := make(record.Record, len(v))
		for key, value := range v {
			out[key] = child(key, value)
		}
		return out
	case record.Object:
		if v == nil {
			return v
		}
		out := make(record.Object, len(v))
		for i, field := range v {
			out[i] = record.Field{Key: field.Key, Value: child(field.Key, field.Value)}
		}
		return out
	case []any:
		if v == nil {
			return v
		}
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = walk(value, text, member)
		}
		return out
	case []record.Record:
		if v == nil {
			return v
		}
		out := make([]record.Record, len(v))
		for i, value := range v {
			out[i], _ = walk(value, text, member).(record.Record)
		}
		return out
	case []string:
		if v == nil {
			return v
		}
		out := make([]string, len(v))
		for i, value := range v {
			out[i] = text(value)
		}
		return out
	}
	return v
}
