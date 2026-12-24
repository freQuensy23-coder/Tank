package feedparser

import (
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type attribute struct {
	name, value string
}

type sgmlHandler interface {
	startTag(tag string, attrs []attribute)
	endTag(tag string)
	charRef(ref string)
	entityRef(ref string)
	data(text string)
	comment(text string)
	instruction(text string)
	declaration(text string)
	parseDeclaration(at int) int
	parseComment(at int, report bool) int
}

type sgmlParser struct {
	handler sgmlHandler
	raw     string
	lastTag string
	closes  bool
	doctype bool
}

func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isHex(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func span(s string, from int, accept func(byte) bool) int {
	for from < len(s) && accept(s[from]) {
		from++
	}
	return from
}

func isAlnum(c byte) bool {
	return isLetter(c) || isDigit(c)
}

func isEntityName(c byte) bool {
	return isAlnum(c) || c == '-' || c == '.'
}

func isTagName(c byte) bool {
	return isAlnum(c) || c == '-' || c == '_' || c == '.' || c == ':'
}

func isBareValue(c byte) bool {
	return isAlnum(c) || strings.IndexByte("][-./,:;+*%?!&$()_#=~'\"@", c) >= 0
}

func skipSpace(s string, from int) int {
	for from < len(s) {
		r, size := utf8.DecodeRuneInString(s[from:])
		if !pytext.IsSpace(r) {
			break
		}
		from += size
	}
	return from
}

func (p *sgmlParser) feed(text string) {
	p.raw = text
	p.lastTag = "???"
	p.scan(false)
	p.scan(true)
}

func (p *sgmlParser) scan(final bool) {
	raw := p.raw
	at, end := 0, len(raw)
	for at < end {
		next := strings.IndexAny(raw[at:], "&<")
		if next < 0 {
			p.handler.data(raw[at:])
			at = end
			break
		}
		if next > 0 {
			p.handler.data(raw[at : at+next])
			at += next
		}
		moved, incomplete := p.markup(at)
		if incomplete {
			break
		}
		if moved > at {
			at = moved
			continue
		}
		limit := p.incomplete(at)
		if limit == end {
			break
		}
		p.handler.data(raw[at:limit])
		at = limit
	}
	if final && at < end {
		p.handler.data(raw[at:])
		at = end
	}
	p.raw = raw[at:]
}

func (p *sgmlParser) markup(at int) (next int, incomplete bool) {
	raw := p.raw
	rest := raw[at:]
	if raw[at] == '&' {
		return p.reference(at), false
	}
	switch {
	case len(rest) > 1 && (rest[1] == '>' || isLetter(rest[1])):
		next = p.parseStartTag(at)
	case strings.HasPrefix(rest, "</"):
		next = p.parseEndTag(at)
	case strings.HasPrefix(rest, "<!--"):
		next = p.handler.parseComment(at, true)
	case strings.HasPrefix(rest, "<?"):
		closing := strings.IndexByte(rest[2:], '>')
		if closing < 0 {
			return at, true
		}
		p.handler.instruction(rest[2 : 2+closing])
		next = at + closing + 3
	case strings.HasPrefix(rest, "<!"):
		next = p.handler.parseDeclaration(at)
	default:
		return at, false
	}
	return next, next < 0
}

func (p *sgmlParser) reference(at int) int {
	raw := p.raw
	start := at + 1
	if start < len(raw) && raw[start] == '#' {
		first := start + 1
		stop := span(raw, first, isDigit)
		if first < len(raw) && raw[first]|0x20 == 'x' {
			if stop = span(raw, first+1, isHex); stop == first+1 {
				return at
			}
		}
		if stop == first || stop == len(raw) || raw[stop] != ';' {
			return at
		}
		p.handler.charRef(raw[first:stop])
		return stop + 1
	}
	if start == len(raw) || !isLetter(raw[start]) {
		return at
	}
	stop := span(raw, start, isEntityName)
	if stop == len(raw) {
		for stop--; stop > start && isAlnum(raw[stop]); stop-- {
			continue
		}
		if stop == start {
			return at
		}
	}
	p.handler.entityRef(raw[start:stop])
	if raw[stop] == ';' {
		return stop + 1
	}
	return stop
}

func (p *sgmlParser) incomplete(at int) int {
	raw := p.raw
	next := at + 1
	if next == len(raw) {
		return next
	}
	inTag := func(c byte) bool { return c != '<' && c != '>' }
	if raw[at] == '&' {
		switch {
		case isLetter(raw[next]):
			return span(raw, next, isAlnum)
		case raw[next] == '#':
			return span(raw, next+1, isDigit)
		}
		return next
	}
	switch {
	case isLetter(raw[next]), raw[next] == '!':
		return span(raw, next, inTag)
	case raw[next] == '/':
		if next+1 < len(raw) && isLetter(raw[next+1]) {
			return span(raw, next+1, inTag)
		}
		return next + 1
	}
	return next
}

func (p *sgmlParser) tagEnd(from int) int {
	raw := p.raw
	at := from
	for at < len(raw) {
		c := raw[at]
		if c == '<' || c == '>' {
			return at
		}
		if c != '"' && c != '\'' {
			at++
			continue
		}
		closing := strings.IndexByte(raw[at+1:], c)
		if closing < 0 || !p.endsValue(at+closing+2) {
			break
		}
		at += closing + 2
	}
	if stop := strings.IndexAny(raw[from:], "<>\n"); stop >= 0 && raw[from+stop] != '\n' {
		return from + stop
	}
	return -1
}

func (p *sgmlParser) endsValue(at int) bool {
	if at >= len(p.raw) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(p.raw[at:])
	if r == '>' || r == '/' || pytext.IsSpace(r) {
		return true
	}
	from := at
	for at < len(p.raw) {
		r, size := utf8.DecodeRuneInString(p.raw[at:])
		if !pytext.IsWord(r) {
			return at > from && r == '='
		}
		at += size
	}
	return false
}

func (p *sgmlParser) parseStartTag(at int) int {
	next := p.startTagEnd(at)
	if p.closes && next > 2 && p.raw[next-2:next] == "/>" {
		p.handler.endTag(p.lastTag)
	}
	return next
}

func (p *sgmlParser) startTagEnd(at int) int {
	raw := p.raw
	if isLetter(raw[at+1]) {
		if stop := span(raw, at+1, isEntityName); stop < len(raw) && raw[stop] == '/' {
			closing := strings.IndexByte(raw[stop+1:], '/')
			if closing < 0 {
				return -1
			}
			tag := pytext.Lower(raw[at+1 : stop])
			p.handler.startTag(tag, nil)
			p.handler.data(raw[stop+1 : stop+1+closing])
			p.endTag(tag)
			return stop + closing + 2
		}
	}
	limit := p.tagEnd(at + 1)
	if limit < 0 {
		return -1
	}
	from, tag := limit, p.lastTag
	if raw[at+1] != '>' {
		from = span(raw, at+1, isTagName)
		tag = pytext.Lower(raw[at+1 : from])
		p.lastTag = tag
	}
	var attrs []attribute
	for from < limit {
		attr, next, ok := scanAttribute(raw, from)
		if !ok {
			break
		}
		attrs = append(attrs, attr)
		from = next
	}
	if raw[limit] == '>' {
		limit++
	}
	p.handler.startTag(tag, attrs)
	return limit
}

func scanAttribute(raw string, from int) (attr attribute, next int, ok bool) {
	start := skipSpace(raw, from)
	if start == len(raw) || !isLetter(raw[start]) && raw[start] != '_' {
		return attribute{}, from, false
	}
	stop := span(raw, start, isTagName)
	attr = attribute{name: pytext.Lower(raw[start:stop]), value: raw[start:stop]}
	if stop < len(raw) && raw[stop] == '$' {
		stop++
	}
	value := skipSpace(raw, stop)
	if value == len(raw) || raw[value] != '=' {
		return attr, stop, true
	}
	value = skipSpace(raw, value+1)
	if value < len(raw) && (raw[value] == '"' || raw[value] == '\'') {
		if closing := strings.IndexByte(raw[value+1:], raw[value]); closing >= 0 {
			attr.value = completeReferences(raw[value+1 : value+1+closing])
			return attr, value + closing + 2, true
		}
	}
	next = span(raw, value, isBareValue)
	text := raw[value:next]
	if text != "" && (text[0] == '"' || text[0] == '\'') && text[len(text)-1] == text[0] {
		text = text[1:max(len(text)-1, 1)]
	}
	attr.value = completeReferences(text)
	return attr, next, true
}

func completeReferences(value string) string {
	if !strings.Contains(value, "&#") {
		return value
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		b.WriteByte(value[i])
		if value[i] != '&' || i+1 == len(value) || value[i+1] != '#' {
			continue
		}
		stop := span(value, i+2, isDigit)
		b.WriteString(value[i+1 : stop])
		if stop > i+2 && (stop == len(value) || value[stop] != ';') {
			b.WriteByte(';')
		}
		i = stop - 1
	}
	return b.String()
}

func (p *sgmlParser) parseEndTag(at int) int {
	limit := p.tagEnd(at + 1)
	if limit < 0 {
		return -1
	}
	tag := ""
	if limit > at+2 {
		tag = pytext.Lower(pytext.Strip(p.raw[at+2 : limit]))
	}
	if p.raw[limit] == '>' {
		limit++
	}
	p.endTag(tag)
	return limit
}

func (p *sgmlParser) endTag(tag string) {
	if tag != "" && isLetter(tag[0]) {
		tag = tag[:span(tag, 0, isTagName)]
	}
	p.handler.endTag(tag)
}

func (p *sgmlParser) parseComment(at int, report bool) int {
	body := at + 4
	for from := body; ; {
		dashes := strings.Index(p.raw[from:], "--")
		if dashes < 0 {
			return -1
		}
		from += dashes
		if stop := skipSpace(p.raw, from+2); stop < len(p.raw) && p.raw[stop] == '>' {
			if report {
				p.handler.comment(p.raw[body:from])
			}
			return stop + 1
		}
		from++
	}
}
