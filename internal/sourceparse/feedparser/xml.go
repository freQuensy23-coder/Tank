package feedparser

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const xmlNamespace = "http://www.w3.org/XML/1998/namespace"

const (
	freeExpansion    = 8 << 20
	largestExpansion = 100
	externalEntity   = "external entity"
)

const (
	badToken      = "not well-formed (invalid token)"
	badSyntax     = "syntax error"
	noElement     = "no element found"
	unclosedToken = "unclosed token"
	afterName     = " \t\r\n>)|,?*+[%"
)

type xmlName struct {
	space, local, prefix string
}

type xmlAttribute struct {
	name  xmlName
	value string
}

type xmlHandler interface {
	mapPrefix(prefix, uri string)
	startElement(name xmlName, attrs []xmlAttribute)
	endElement(name xmlName)
	characters(text string)
}

type xmlError struct {
	message string
	at      int
}

type binding struct {
	prefix, uri string
	depth       int
}

type openElement struct {
	raw  string
	name xmlName
}

type xmlParser struct {
	xmlScanner
	handler  xmlHandler
	entities map[string]string
	outer    map[string]string
	external bool
	bindings []binding
	open     []openElement
	expanded []string
	outside  int
	inserted int
}

func parseXML(data string, handler xmlHandler) (problem string) {
	p := &xmlParser{xmlScanner: xmlScanner{data: data}, handler: handler, entities: map[string]string{}, outer: map[string]string{}}
	failure := p.document()
	if failure == nil {
		return ""
	}
	line, column := position(data, failure.at)
	return fmt.Sprintf("<unknown>:%d:%d: %s", line, column, failure.message)
}

func position(data string, at int) (line, column int) {
	head := strings.ReplaceAll(data[:min(at, len(data))], "\r\n", "\n")
	head = strings.ReplaceAll(head, "\r", "\n")
	return strings.Count(head, "\n") + 1, utf8.RuneCountInString(head[strings.LastIndexByte(head, '\n')+1:])
}

func tokenError(t token, start int) *xmlError {
	if t.kind == tokenPartial {
		return &xmlError{unclosedToken, start}
	}
	return &xmlError{badToken, t.next}
}

func (p *xmlParser) document() *xmlError {
	at := len(newDeclaration)
	sawDoctype := false
	for {
		if at = p.skip(at); at == len(p.data) {
			return &xmlError{noElement, at}
		}
		switch {
		case p.data[at] != '<':
			return p.misplaced(at, badSyntax)
		case at+1 == len(p.data):
			return &xmlError{unclosedToken, at}
		case p.nameStart(at+1) > 0:
			next, failure := p.content(at)
			if failure != nil {
				return failure
			}
			return p.epilog(next)
		case p.data[at+1] == '!' && !strings.HasPrefix(p.data[at:], "<!-"):
			next, failure := p.doctype(at, sawDoctype)
			if failure != nil {
				return failure
			}
			sawDoctype = true
			at = next
			continue
		case p.data[at+1] != '!' && p.data[at+1] != '?':
			return &xmlError{badToken, at + 1}
		}
		next, failure := p.miscellaneous(at)
		if failure != nil {
			return failure
		}
		at = next
	}
}

func (p *xmlParser) miscellaneous(at int) (int, *xmlError) {
	t := p.opened(at)
	switch t.kind {
	case tokenComment, tokenInstruction:
		return t.next, nil
	case tokenXMLDeclaration:
		return 0, &xmlError{"XML or text declaration not at start of entity", at}
	}
	return 0, tokenError(t, at)
}

func (p *xmlParser) misplaced(at int, message string) *xmlError {
	c := p.data[at]
	switch {
	case p.nameChar(at) > 0 || c == ':':
		for next := at; next < len(p.data); {
			size := p.nameChar(next)
			if size == 0 && p.data[next] == ':' {
				if next > at && next+1 == len(p.data) {
					return &xmlError{unclosedToken, at}
				}
				size = 1
			}
			if size == 0 {
				if strings.IndexByte(afterName, p.data[next]) < 0 {
					return &xmlError{badToken, next}
				}
				break
			}
			next += size
		}
		return &xmlError{message, at}
	case c == '"' || c == '\'':
		for next := at + 1; next < len(p.data); {
			if p.data[next] == c {
				if next+1 < len(p.data) && strings.IndexByte(" \t\r\n>%[", p.data[next+1]) < 0 {
					return &xmlError{badToken, next + 1}
				}
				return &xmlError{message, at}
			}
			size, ok := p.legal(next)
			if !ok {
				return &xmlError{badToken, next}
			}
			next += size
		}
		return &xmlError{unclosedToken, at}
	case c == '#':
		if next, t, ok := p.name(at+1, false); !ok {
			if t.kind == tokenPartial && next > at+1 {
				return &xmlError{message, at}
			}
			return tokenError(t, at)
		} else if strings.IndexByte(" \t\r\n)>%|", p.data[next]) < 0 {
			return &xmlError{badToken, next}
		}
		return &xmlError{message, at}
	case c == '%' && at+1 == len(p.data):
		return &xmlError{unclosedToken, at}
	case c == ')' && at+1 < len(p.data) && strings.IndexByte(" \t\r\n>),|*+?", p.data[at+1]) < 0:
		return &xmlError{badToken, at + 1}
	case strings.IndexByte(",[]()|>", c) >= 0:
		return &xmlError{message, at}
	}
	return &xmlError{badToken, at}
}

func (p *xmlParser) epilog(at int) *xmlError {
	for {
		if at = p.skip(at); at == len(p.data) {
			return nil
		}
		const junk = "junk after document element"
		switch {
		case p.data[at] != '<':
			return p.misplaced(at, junk)
		case at+1 == len(p.data):
			return &xmlError{unclosedToken, at}
		case p.nameStart(at+1) > 0:
			return &xmlError{junk, at}
		case p.data[at+1] == '!' && !strings.HasPrefix(p.data[at:], "<!-"):
			if t, ok := p.declarationName(at); !ok {
				return tokenError(t, at)
			}
			return &xmlError{junk, at}
		case p.data[at+1] != '!' && p.data[at+1] != '?':
			return &xmlError{badToken, at + 1}
		}
		next, failure := p.miscellaneous(at)
		if failure != nil {
			if strings.HasPrefix(failure.message, "XML or") {
				failure.message = junk
			}
			return failure
		}
		at = next
	}
}

func (p *xmlParser) content(at int) (next int, failure *xmlError) {
	data := p.data
	base := len(p.open)
	for at < len(data) {
		start := at
		switch data[at] {
		case '<':
			t := p.opened(at)
			at = t.next
			switch t.kind {
			case tokenBroken, tokenPartial:
				return 0, tokenError(t, start)
			case tokenXMLDeclaration:
				return 0, &xmlError{"XML or text declaration not at start of entity", start}
			case tokenStart, tokenEmpty:
				failure = p.element(start, t.kind == tokenEmpty)
			case tokenEnd:
				failure = p.endElement(start, base)
			case tokenSection:
				at, failure = p.section(at)
			}
			if failure != nil {
				return 0, failure
			}
			if len(p.open) == 0 {
				return at, nil
			}
		case '&':
			t := p.reference(at)
			at = t.next
			if t.kind == tokenBroken || t.kind == tokenPartial {
				return 0, tokenError(t, start)
			}
			if failure = p.expand(start, t); failure != nil {
				return 0, failure
			}
		default:
			if at, failure = p.text(at, false); failure != nil {
				return 0, failure
			}
		}
	}
	if len(p.expanded) > 0 && len(p.open) == base {
		return at, nil
	}
	return 0, &xmlError{noElement, at}
}

func (p *xmlParser) text(from int, section bool) (next int, failure *xmlError) {
	at := from
	for at < len(p.data) {
		c := p.data[at]
		if strings.HasPrefix(p.data[at:], "]]>") {
			if section {
				break
			}
			return 0, &xmlError{badToken, at + 2}
		}
		if !section && (c == '<' || c == '&') {
			break
		}
		size, ok := p.legal(at)
		if !ok {
			return 0, &xmlError{badToken, at}
		}
		at += size
	}
	if at > from {
		p.handler.characters(normalLines(p.data[from:at]))
	}
	return at, nil
}

func normalLines(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

func (p *xmlParser) section(at int) (next int, failure *xmlError) {
	at, failure = p.text(at, true)
	if failure != nil {
		return 0, failure
	}
	if at == len(p.data) {
		switch {
		case strings.HasSuffix(p.data, "]]"):
			at -= 2
		case strings.HasSuffix(p.data, "]"):
			at--
		}
		return 0, &xmlError{"unclosed CDATA section", at}
	}
	return at + 3, nil
}

func predefined(name string) (text string, ok bool) {
	switch name {
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "amp":
		return "&", true
	case "quot":
		return `"`, true
	case "apos":
		return "'", true
	}
	return "", false
}

func characterReference(raw string) (text string, ok bool) {
	digits, base := raw[2:len(raw)-1], 10
	if digits[0] == 'x' {
		digits, base = digits[1:], 16
	}
	code, err := strconv.ParseInt(digits, base, 32)
	if err != nil || code > utf8.MaxRune || !utf8.ValidRune(rune(code)) || code == 0xfffe || code == 0xffff {
		return "", false
	}
	if code < ' ' && !isXMLSpace(byte(code)) {
		return "", false
	}
	return string(rune(code)), true
}

func (p *xmlParser) count(start, end int, inserted string) *xmlError {
	if len(p.expanded) == 0 {
		p.outside = end
	}
	p.inserted += len(inserted)
	if total := p.outside + p.inserted; total >= freeExpansion && total > largestExpansion*p.outside {
		return &xmlError{"limit on input amplification factor (from DTD and entities) breached", start}
	}
	return nil
}

func (p *xmlParser) expand(start int, t token) *xmlError {
	raw := p.data[start:t.next]
	if t.kind == tokenCharacter {
		text, ok := characterReference(raw)
		if !ok {
			return &xmlError{"reference to invalid character number", start}
		}
		p.handler.characters(text)
		return nil
	}
	name := raw[1 : len(raw)-1]
	if text, ok := predefined(name); ok {
		p.handler.characters(text)
		return nil
	}
	text, known := p.entities[name]
	switch {
	case !known && p.external, p.outer[name] == externalEntity:
		return nil
	case !known:
		return &xmlError{"undefined entity", start}
	case p.outer[name] != "":
		return &xmlError{"reference to " + p.outer[name], start}
	case slices.Contains(p.expanded, name):
		return &xmlError{"recursive entity reference", start}
	}
	if failure := p.count(start, t.next, text); failure != nil {
		return failure
	}
	outer := p.data
	p.data, p.expanded = text, append(p.expanded, name)
	_, failure := p.content(0)
	p.data, p.expanded = outer, p.expanded[:len(p.expanded)-1]
	if failure != nil {
		failure.at = start
	}
	return failure
}

func (p *xmlParser) value(start int, attr rawAttribute) (string, *xmlError) {
	raw := p.data[attr.value:attr.end]
	if !strings.ContainsAny(raw, "&\t\r\n") {
		return raw, nil
	}
	var b strings.Builder
	failure := p.replace(&b, raw, start, attr)
	return b.String(), failure
}

func (p *xmlParser) replace(b *strings.Builder, raw string, start int, attr rawAttribute) *xmlError {
	inner := xmlScanner{data: raw}
	for at := 0; at < len(raw); at++ {
		switch raw[at] {
		case '<':
			return &xmlError{badToken, start}
		case '&':
			t := inner.reference(at)
			if t.kind != tokenCharacter && t.kind != tokenReference {
				return &xmlError{badToken, start}
			}
			if failure := p.insert(b, raw[at:t.next], start, attr.value+at, attr); failure != nil {
				return failure
			}
			at = t.next - 1
		case '\r':
			if len(p.expanded) == 0 && at+1 < len(raw) && raw[at+1] == '\n' {
				at++
			}
			b.WriteByte(' ')
		case '\t', '\n':
			b.WriteByte(' ')
		default:
			b.WriteByte(raw[at])
		}
	}
	return nil
}

func (p *xmlParser) insert(b *strings.Builder, raw string, start, at int, attr rawAttribute) *xmlError {
	name := raw[1 : len(raw)-1]
	if name[0] == '#' {
		text, ok := characterReference(raw)
		if !ok {
			return &xmlError{"reference to invalid character number", at}
		}
		b.WriteString(text)
		return nil
	}
	if text, ok := predefined(name); ok {
		b.WriteString(text)
		return nil
	}
	text, known := p.entities[name]
	switch {
	case !known && p.external:
		return nil
	case !known:
		return &xmlError{"undefined entity", start}
	case p.outer[name] == externalEntity:
		return &xmlError{"reference to external entity in attribute", at}
	case p.outer[name] != "":
		return &xmlError{"reference to " + p.outer[name], at}
	case slices.Contains(p.expanded, name):
		return &xmlError{"recursive entity reference", start}
	}
	if failure := p.count(start, attr.end, text); failure != nil {
		return failure
	}
	p.expanded = append(p.expanded, name)
	failure := p.replace(b, text, start, attr)
	p.expanded = p.expanded[:len(p.expanded)-1]
	if failure != nil {
		failure.at = start
	}
	return failure
}
