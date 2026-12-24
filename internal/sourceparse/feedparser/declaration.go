package feedparser

import (
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	unfinished = -1
	invalid    = -2
)

func (p *sgmlParser) scanName(at int) (name string, next int) {
	if at == len(p.raw) {
		return "", unfinished
	}
	if at > len(p.raw) || !isLetter(p.raw[at]) {
		p.handler.data(p.raw)
		return "", unfinished
	}
	stop := span(p.raw, at, isTagName)
	next = skipSpace(p.raw, stop)
	if next == len(p.raw) {
		return "", unfinished
	}
	return pytext.Lower(p.raw[at:stop]), next
}

func (p *sgmlParser) quoted(at int) int {
	closing := strings.IndexByte(p.raw[at+1:], p.raw[at])
	if closing < 0 {
		return unfinished
	}
	return skipSpace(p.raw, at+closing+2)
}

func (p *sgmlParser) scanDeclaration(at int) int {
	raw := p.raw
	next := at + 2
	if next == len(raw) || raw[next] == '-' {
		return unfinished
	}
	if raw[next] == '>' {
		return next + 1
	}
	if raw[next] == '[' {
		return p.markedSection(at)
	}
	kind, next := p.scanName(next)
	if next < 0 {
		return next
	}
	p.doctype = p.doctype || kind == "doctype"
	for next < len(raw) {
		c := raw[next]
		switch {
		case c == '>':
			if kind == "doctype" {
				p.handler.declaration(raw[at+2 : next])
			}
			return next + 1
		case c == '"' || c == '\'':
			next = p.quoted(next)
		case isLetter(c):
			_, next = p.scanName(next)
		case c == '=' && !p.doctype:
			next++
		case c == '[' && kind == "doctype":
			next = p.doctypeSubset(next + 1)
		default:
			return invalid
		}
		if next < 0 {
			return next
		}
	}
	return unfinished
}

func (p *sgmlParser) markedSection(at int) int {
	name, next := p.scanName(at + 3)
	if next < 0 {
		return next
	}
	brackets := 2
	switch name {
	case "temp", "cdata", "ignore", "include", "rcdata":
	case "if", "else", "endif":
		brackets = 1
	default:
		return invalid
	}
	for from := at + 3; ; from++ {
		found := strings.IndexByte(p.raw[from:], ']')
		if found < 0 {
			return unfinished
		}
		from += found
		stop := skipSpace(p.raw, from+1)
		if brackets == 2 {
			if stop == len(p.raw) || p.raw[stop] != ']' {
				continue
			}
			stop = skipSpace(p.raw, stop+1)
		}
		if stop < len(p.raw) && p.raw[stop] == '>' {
			return stop + 1
		}
	}
}

func (p *sgmlParser) doctypeSubset(at int) int {
	raw := p.raw
	for at < len(raw) {
		r, size := utf8.DecodeRuneInString(raw[at:])
		switch {
		case r == '<':
			at = p.subsetDeclaration(at)
		case r == '%':
			if at+1 == len(raw) {
				return unfinished
			}
			if _, at = p.scanName(at + 1); at >= 0 && raw[at] == ';' {
				at++
			}
		case r == ']':
			at = skipSpace(raw, at+1)
			if at == len(raw) {
				return unfinished
			}
			if raw[at] != '>' {
				return invalid
			}
			return at
		case pytext.IsSpace(r):
			at += size
		default:
			return invalid
		}
		if at < 0 {
			return at
		}
	}
	return unfinished
}

func (p *sgmlParser) subsetDeclaration(at int) int {
	raw := p.raw
	switch {
	case at+1 == len(raw):
		return unfinished
	case raw[at+1] != '!':
		return invalid
	case at+4 > len(raw):
		return unfinished
	case strings.HasPrefix(raw[at:], "<!--"):
		return p.handler.parseComment(at, false)
	}
	kind, next := p.scanName(at + 2)
	if next < 0 {
		return next
	}
	switch kind {
	case "element":
		if _, next = p.scanName(next); next < 0 {
			return next
		}
		closing := strings.IndexByte(raw[next:], '>')
		if closing < 0 {
			return unfinished
		}
		return next + closing + 1
	case "attlist":
		return p.attributeList(next)
	case "entity":
		if raw[next] == '%' {
			if next = skipSpace(raw, next+1); next == len(raw) {
				return unfinished
			}
		}
		return p.names(next)
	case "notation":
		return p.names(next)
	}
	return invalid
}

func (p *sgmlParser) names(at int) int {
	_, at = p.scanName(at)
	for at >= 0 {
		if at == len(p.raw) {
			return unfinished
		}
		switch p.raw[at] {
		case '>':
			return at + 1
		case '"', '\'':
			at = p.quoted(at)
		default:
			_, at = p.scanName(at)
		}
	}
	return at
}

func (p *sgmlParser) attributeList(at int) int {
	raw := p.raw
	_, at = p.scanName(at)
	if at < 0 {
		return unfinished
	}
	if raw[at] == '>' {
		return at + 1
	}
	for {
		if _, at = p.scanName(at); at < 0 {
			return at
		}
		if raw[at] == '(' {
			closing := strings.IndexByte(raw[at:], ')')
			if closing < 0 {
				return unfinished
			}
			at = skipSpace(raw, at+closing+1)
		} else if _, at = p.scanName(at); at < 0 {
			return unfinished
		}
		if at == len(raw) {
			return unfinished
		}
		if raw[at] == '"' || raw[at] == '\'' {
			if at = p.quoted(at); at < 0 || at == len(raw) {
				return unfinished
			}
		}
		if raw[at] == '#' {
			if at+1 == len(raw) {
				return unfinished
			}
			if _, at = p.scanName(at + 1); at < 0 {
				return at
			}
		}
		if raw[at] == '>' {
			return at + 1
		}
	}
}
