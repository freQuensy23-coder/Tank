package mistune

import (
	"strings"
	"unicode/utf8"
)

const maxLabel = 999

func labelEnd(s string, pos int) int {
	if !closesWithin(s, pos) {
		return -1
	}
	for units := 0; units < maxLabel && pos < len(s); units++ {
		c := s[pos]
		if c == '[' || c == ']' {
			break
		}
		if c == '\\' {
			if pos+1 >= len(s) || s[pos+1] == '\n' {
				break
			}
			pos++
		}
		_, size := utf8.DecodeRuneInString(s[pos:])
		pos += size
	}
	if pos < len(s) && s[pos] == ']' {
		return pos
	}
	return -1
}

func closesWithin(s string, pos int) bool {
	at := strings.IndexByte(tail(s, pos), ']')
	return at >= 0 && utf8.RuneCountInString(s[pos:pos+at]) <= maxLabel
}

func parseLabel(s string, pos int) (label string, next int) {
	end := labelEnd(s, pos)
	if end < 0 || utf8.RuneCountInString(s[pos:end]) > maxLabel {
		return "", -1
	}
	return s[pos:end], end + 1
}

func linkStart(s string, pos int) int {
	pos = skipBlanks(s, pos)
	if pos < len(s) && (s[pos] == '\n' || s[pos] == '\r') {
		if s[pos] == '\r' && pos+1 < len(s) && s[pos+1] == '\n' {
			pos++
		}
		pos = skipBlanks(s, pos+1)
	}
	return pos
}

func parseHref(s string, start int, block bool) (href string, next int) {
	pos := linkStart(s, start)
	if pos >= len(s) {
		return "", -1
	}
	if s[pos] == '<' {
		return parseAngleHref(s, pos+1)
	}
	if block && strings.IndexByte(asciiWhitespace, s[pos]) >= 0 {
		return "", -1
	}
	start = pos
	level := 0
	for pos < len(s) {
		c := s[pos]
		if strings.IndexByte(asciiWhitespace, c) >= 0 || c == ')' && level == 0 {
			break
		}
		if c < ' ' || c == 0x7f {
			return "", -1
		}
		if escapedAt(s, pos) {
			pos += 2
			continue
		}
		switch c {
		case '(':
			level++
			if level > maxNested {
				return "", -1
			}
		case ')':
			level--
		}
		pos++
	}
	if level != 0 {
		return "", -1
	}
	return s[start:pos], pos
}

func parseAngleHref(s string, start int) (href string, next int) {
	for pos := start; pos < len(s); pos++ {
		switch c := s[pos]; {
		case c == '>':
			return s[start:pos], pos + 1
		case escapedAt(s, pos):
			pos++
		case c == '<' || c == '\n' || c == '\r' || c == 0:
			return "", -1
		}
	}
	return "", -1
}

func titleEnd(s string, pos, limit int) int {
	s = s[:min(limit, len(s))]
	if pos >= len(s) || strings.IndexByte(asciiWhitespace, s[pos]) < 0 {
		return -1
	}
	pos = skipASCIISpace(s, pos)
	if pos >= len(s) {
		return -1
	}
	opener := s[pos]
	closer := opener
	switch opener {
	case '(':
		closer = ')'
	case '\'', '"':
	default:
		return -1
	}
	for pos++; pos < len(s); pos++ {
		c := s[pos]
		if c == 0 || opener == '(' && c == '(' || c == '\n' && blankFollows(s, pos) {
			return -1
		}
		if escapedAt(s, pos) {
			pos++
			continue
		}
		if c == closer {
			return pos + 1
		}
	}
	return -1
}

func blankFollows(s string, newline int) bool {
	pos := skipBlanks(s, newline+1)
	return pos < len(s) && s[pos] == '\n'
}

func parseDestination(s string, pos int) (url string, next int) {
	href, next := parseHref(s, pos, false)
	if next < 0 {
		return "", -1
	}
	if end := titleEnd(s, next, len(s)); end >= 0 {
		next = end
	}
	next = skipASCIISpace(s, next)
	if next >= len(s) || s[next] != ')' {
		return "", -1
	}
	return escapeURL(unescapeChars(href)), next + 1
}
