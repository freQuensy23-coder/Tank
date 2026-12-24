package feedparser

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind int

const (
	tokenBroken tokenKind = iota
	tokenPartial
	tokenStart
	tokenEmpty
	tokenEnd
	tokenReference
	tokenCharacter
	tokenComment
	tokenInstruction
	tokenXMLDeclaration
	tokenSection
)

type token struct {
	kind tokenKind
	next int
}

type rawAttribute struct {
	from, to, value, end int
}

type xmlScanner struct {
	data       string
	attributes []rawAttribute
	nameEnd    int
}

func isXMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func (s *xmlScanner) legal(at int) (size int, ok bool) {
	c := s.data[at]
	if c < utf8.RuneSelf {
		return 1, c >= ' ' || c == '\t' || c == '\n' || c == '\r'
	}
	r, size := utf8.DecodeRuneInString(s.data[at:])
	return size, (r != utf8.RuneError || size > 1) && r != 0xfffe && r != 0xffff
}

func (s *xmlScanner) nameStart(at int) (size int) {
	c := s.data[at]
	if c < utf8.RuneSelf {
		if isLetter(c) || c == '_' {
			return 1
		}
		return 0
	}
	if r, size := utf8.DecodeRuneInString(s.data[at:]); unicode.IsLetter(r) {
		return size
	}
	return 0
}

func (s *xmlScanner) nameChar(at int) (size int) {
	c := s.data[at]
	if c < utf8.RuneSelf {
		if isAlnum(c) || c == '_' || c == '-' || c == '.' {
			return 1
		}
		return 0
	}
	r, size := utf8.DecodeRuneInString(s.data[at:])
	if unicode.In(r, unicode.L, unicode.Mn, unicode.Mc, unicode.Nd) || r == 0xb7 {
		return size
	}
	return 0
}

func broken(at int) token {
	return token{tokenBroken, at}
}

func (s *xmlScanner) name(at int, colons bool) (next int, t token, ok bool) {
	data := s.data
	if at >= len(data) {
		return at, token{kind: tokenPartial}, false
	}
	size := s.nameStart(at)
	if size == 0 {
		return at, broken(at), false
	}
	for at += size; at < len(data); at += size {
		if size = s.nameChar(at); size > 0 {
			continue
		}
		if data[at] != ':' || !colons {
			return at, token{}, true
		}
		colons = false
		if at++; at == len(data) {
			break
		}
		if size = s.nameStart(at); size == 0 {
			return at, broken(at), false
		}
	}
	return at, token{kind: tokenPartial}, false
}

func (s *xmlScanner) skip(at int) int {
	return span(s.data, at, isXMLSpace)
}

func (s *xmlScanner) opened(at int) token {
	data := s.data
	at++
	if at == len(data) {
		return token{kind: tokenPartial}
	}
	switch data[at] {
	case '!':
		switch {
		case at+1 == len(data):
			return token{kind: tokenPartial}
		case data[at+1] == '-':
			return s.comment(at + 2)
		case data[at+1] == '[':
			return s.literal(at+2, "CDATA[", tokenSection)
		}
		return broken(at + 1)
	case '?':
		return s.instruction(at + 1)
	case '/':
		return s.endTag(at + 1)
	}
	return s.startTag(at)
}

func (s *xmlScanner) literal(at int, text string, kind tokenKind) token {
	for i := range len(text) {
		if at+i == len(s.data) {
			return token{kind: tokenPartial}
		}
		if s.data[at+i] != text[i] {
			return broken(at + i)
		}
	}
	return token{kind, at + len(text)}
}

func (s *xmlScanner) comment(at int) token {
	data := s.data
	if at == len(data) {
		return token{kind: tokenPartial}
	}
	if data[at] != '-' {
		return broken(at)
	}
	for at++; at < len(data); {
		if strings.HasPrefix(data[at:], "--") {
			if at+2 == len(data) {
				break
			}
			if data[at+2] != '>' {
				return broken(at + 2)
			}
			return token{tokenComment, at + 3}
		}
		size, ok := s.legal(at)
		if !ok {
			return broken(at)
		}
		at += size
	}
	return token{kind: tokenPartial}
}

func (s *xmlScanner) instruction(at int) token {
	data := s.data
	target := at
	at, t, ok := s.name(at, false)
	if !ok {
		return t
	}
	kind := tokenInstruction
	if name := data[target:at]; name == "xml" {
		kind = tokenXMLDeclaration
	} else if strings.EqualFold(name, "xml") {
		return broken(at)
	}
	if data[at] == '?' {
		if at+1 == len(data) {
			return token{kind: tokenPartial}
		}
		if data[at+1] != '>' {
			return broken(at + 1)
		}
		return token{kind, at + 2}
	}
	if !isXMLSpace(data[at]) {
		return broken(at)
	}
	for at < len(data) {
		if strings.HasPrefix(data[at:], "?>") {
			return token{kind, at + 2}
		}
		size, ok := s.legal(at)
		if !ok {
			return broken(at)
		}
		at += size
	}
	return token{kind: tokenPartial}
}

func (s *xmlScanner) endTag(at int) token {
	data := s.data
	if at == len(data) {
		return token{kind: tokenPartial}
	}
	size := s.nameStart(at)
	if size == 0 {
		return broken(at)
	}
	for at += size; at < len(data); at += size {
		if size = s.nameChar(at); size == 0 && data[at] == ':' {
			size = 1
		}
		if size == 0 {
			break
		}
	}
	s.nameEnd = at
	return s.closing(s.skip(at), tokenEnd)
}

func (s *xmlScanner) closing(at int, kind tokenKind) token {
	if at == len(s.data) {
		return token{kind: tokenPartial}
	}
	if s.data[at] != '>' {
		return broken(at)
	}
	return token{kind, at + 1}
}

func (s *xmlScanner) startTag(at int) token {
	data := s.data
	s.attributes = s.attributes[:0]
	at, t, ok := s.name(at, true)
	if !ok {
		return t
	}
	s.nameEnd = at
	for {
		start := s.skip(at)
		switch {
		case start == len(data):
			return token{kind: tokenPartial}
		case data[start] == '>':
			return token{tokenStart, start + 1}
		case data[start] == '/':
			return s.closing(start+1, tokenEmpty)
		case start == at:
			return broken(at)
		}
		if at, t, ok = s.attribute(start); !ok {
			return t
		}
	}
}

func (s *xmlScanner) attribute(from int) (next int, t token, ok bool) {
	data := s.data
	to, t, ok := s.name(from, true)
	if !ok {
		return 0, t, false
	}
	at := s.skip(to)
	if at == len(data) {
		return 0, token{kind: tokenPartial}, false
	}
	if data[at] != '=' {
		return 0, broken(at), false
	}
	at = s.skip(at + 1)
	if at == len(data) {
		return 0, token{kind: tokenPartial}, false
	}
	quote := data[at]
	if quote != '"' && quote != '\'' {
		return 0, broken(at), false
	}
	value := at + 1
	for at = value; at < len(data); {
		switch data[at] {
		case quote:
			s.attributes = append(s.attributes, rawAttribute{from, to, value, at})
			return at + 1, token{}, true
		case '<':
			return 0, broken(at), false
		case '&':
			if t = s.reference(at); t.kind == tokenBroken || t.kind == tokenPartial {
				return 0, t, false
			}
			at = t.next
			continue
		}
		size, ok := s.legal(at)
		if !ok {
			return 0, broken(at), false
		}
		at += size
	}
	return 0, token{kind: tokenPartial}, false
}

func (s *xmlScanner) reference(at int) token {
	data := s.data
	at++
	if at == len(data) {
		return token{kind: tokenPartial}
	}
	var stop int
	kind := tokenReference
	if data[at] == '#' {
		kind = tokenCharacter
		at++
		digit := isDigit
		if at < len(data) && data[at] == 'x' {
			at++
			digit = isHex
		}
		if stop = span(data, at, digit); stop == at && stop < len(data) {
			return broken(stop)
		}
	} else {
		var t token
		var ok bool
		if stop, t, ok = s.name(at, false); !ok {
			return t
		}
	}
	if stop == len(data) {
		return token{kind: tokenPartial}
	}
	if data[stop] != ';' {
		return broken(stop)
	}
	return token{kind, stop + 1}
}
