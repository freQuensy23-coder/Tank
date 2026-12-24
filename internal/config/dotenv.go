package config

import (
	"regexp"
	"strings"
	"unicode"
)

var variable = regexp.MustCompile(`\$\{([^}:]*)(?::-([^}]*))?\}`)

type scanner struct{ rest string }

type binding struct {
	key      string
	value    string
	hasValue bool
}

func pythonSpace(r rune) bool { return unicode.IsSpace(r) || 0x1c <= r && r <= 0x1f }

func inlineSpace(r rune) bool { return r != '\n' && pythonSpace(r) }

func (s *scanner) take(accept func(rune) bool) string {
	end := strings.IndexFunc(s.rest, func(r rune) bool { return !accept(r) })
	if end < 0 {
		end = len(s.rest)
	}
	taken := s.rest[:end]
	s.rest = s.rest[end:]
	return taken
}

func (s *scanner) newline() bool {
	rest, ok := strings.CutPrefix(s.rest, "\n")
	s.rest = rest
	return ok || rest == ""
}

func inLine(r rune) bool { return r != '\n' }

func (s *scanner) quoted(quote byte) (string, bool) {
	for i := 1; i < len(s.rest); i++ {
		switch s.rest[i] {
		case quote:
			value := s.rest[1:i]
			s.rest = s.rest[i+1:]
			return value, true
		case '\\':
			i++
		}
	}
	return "", false
}

func (s *scanner) key() (string, bool) {
	if strings.HasPrefix(s.rest, "#") {
		return "", true
	}
	if strings.HasPrefix(s.rest, "'") {
		end := strings.IndexByte(s.rest[1:], '\'')
		if end < 1 {
			return "", false
		}
		key := s.rest[1 : end+1]
		s.rest = s.rest[end+2:]
		return key, true
	}
	key := s.take(func(r rune) bool { return r != '=' && r != '#' && !pythonSpace(r) })
	return key, key != ""
}

func (s *scanner) value() (string, bool) {
	switch {
	case strings.HasPrefix(s.rest, "'"):
		value, ok := s.quoted('\'')
		return unescape(value, `\'`), ok
	case strings.HasPrefix(s.rest, `"`):
		value, ok := s.quoted('"')
		return unescape(value, `\'"abfnrtv`), ok
	}
	return stripComment(s.take(inLine)), true
}

func stripComment(value string) string {
	previousSpace := false
	for i, r := range value {
		if r == '#' && previousSpace {
			value = value[:i]
			break
		}
		previousSpace = pythonSpace(r)
	}
	return strings.TrimRightFunc(value, pythonSpace)
}

func unescape(value, allowed string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			if strings.IndexByte(allowed, value[i+1]) >= 0 {
				i++
				if at := strings.IndexByte("abfnrtv", value[i]); at >= 0 {
					out.WriteByte("\a\b\f\n\r\t\v"[at])
				} else {
					out.WriteByte(value[i])
				}
				continue
			}
		}
		out.WriteByte(value[i])
	}
	return out.String()
}

func (s *scanner) binding() (binding, bool) {
	var b binding
	s.take(pythonSpace)
	if s.rest == "" {
		return b, true
	}
	if after, ok := strings.CutPrefix(s.rest, "export"); ok {
		if trimmed := strings.TrimLeftFunc(after, inlineSpace); trimmed != after {
			s.rest = trimmed
		}
	}
	key, ok := s.key()
	if !ok {
		return b, false
	}
	b.key = key
	s.take(inlineSpace)
	if strings.HasPrefix(s.rest, "=") {
		s.rest = s.rest[1:]
		padded := s.take(inlineSpace) != ""
		b.hasValue = true
		if !padded || !strings.HasPrefix(s.rest, "#") {
			if b.value, ok = s.value(); !ok {
				return b, false
			}
		}
	}
	if trimmed := strings.TrimLeftFunc(s.rest, inlineSpace); strings.HasPrefix(trimmed, "#") {
		s.rest = trimmed
		s.take(inLine)
	}
	s.take(inlineSpace)
	return b, s.newline()
}

func parseDotEnv(text string, env map[string]string) variables {
	s := scanner{rest: strings.TrimPrefix(text, "\ufeff")}
	s.rest = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s.rest)
	resolved := map[string]string{}
	missing := map[string]bool{}
	var order []string
	for s.rest != "" {
		b, ok := s.binding()
		if !ok {
			s.take(inLine)
			s.newline()
			continue
		}
		if b.key == "" {
			continue
		}
		if _, seen := resolved[b.key]; !seen {
			order = append(order, b.key)
		}
		missing[b.key] = !b.hasValue
		resolved[b.key] = variable.ReplaceAllStringFunc(b.value, func(reference string) string {
			match := variable.FindStringSubmatch(reference)
			if value, ok := resolved[match[1]]; ok {
				return value
			}
			if value, ok := env[match[1]]; ok {
				return value
			}
			return match[2]
		})
	}
	out := variables{}
	for _, name := range order {
		if missing[name] {
			delete(out, strings.ToLower(name))
		} else {
			out[strings.ToLower(name)] = resolved[name]
		}
	}
	return out
}
