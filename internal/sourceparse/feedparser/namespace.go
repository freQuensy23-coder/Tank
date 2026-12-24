package feedparser

import "strings"

func (p *xmlParser) element(start int, empty bool) *xmlError {
	raw := p.data[start+1 : p.nameEnd]
	depth := len(p.open) + 1
	seen := map[string]bool{}
	attrs := make([]xmlAttribute, 0, len(p.attributes))
	for _, found := range p.attributes {
		name := p.data[found.from:found.to]
		if seen[name] {
			return &xmlError{"duplicate attribute", found.from}
		}
		seen[name] = true
		value, failure := p.value(start, found)
		if failure != nil {
			return failure
		}
		prefix, declared := strings.CutPrefix(name, "xmlns:")
		if name == "xmlns" {
			prefix = ""
		}
		if declared || name == "xmlns" {
			if message := p.bind(prefix, declared, value, depth); message != "" {
				return &xmlError{message, start}
			}
			continue
		}
		attrs = append(attrs, xmlAttribute{name: xmlName{local: name}, value: value})
	}
	expanded := map[xmlName]bool{}
	for i := range attrs {
		prefix, local, prefixed := strings.Cut(attrs[i].name.local, ":")
		if !prefixed {
			continue
		}
		uri, ok := p.lookup(prefix)
		if !ok {
			return &xmlError{"unbound prefix", start}
		}
		if expanded[xmlName{space: uri, local: local}] {
			return &xmlError{"duplicate attribute", start}
		}
		expanded[xmlName{space: uri, local: local}] = true
		attrs[i].name = xmlName{uri, local, prefix}
	}
	prefix, local, prefixed := strings.Cut(raw, ":")
	if !prefixed {
		prefix, local = "", raw
	}
	uri, ok := p.lookup(prefix)
	if !ok && prefixed {
		return &xmlError{"unbound prefix", start}
	}
	name := xmlName{uri, local, prefix}
	p.handler.startElement(name, attrs)
	p.open = append(p.open, openElement{raw, name})
	if empty {
		p.finish()
	}
	return nil
}

func (p *xmlParser) bind(prefix string, prefixed bool, uri string, depth int) (problem string) {
	switch {
	case prefix == "xmlns":
		return "reserved prefix (xmlns) must not be declared or undeclared"
	case prefix == "xml" && uri != xmlNamespace:
		return "reserved prefix (xml) must not be undeclared or bound to another namespace name"
	case prefix != "xml" && uri == xmlNamespace, uri == "http://www.w3.org/2000/xmlns/":
		return "prefix must not be bound to one of the reserved namespace names"
	case prefixed && uri == "":
		return "must not undeclare prefix"
	case strings.Contains(uri, " "):
		return badSyntax
	}
	p.bindings = append(p.bindings, binding{prefix, uri, depth})
	p.handler.mapPrefix(prefix, uri)
	return ""
}

func (p *xmlParser) lookup(prefix string) (uri string, ok bool) {
	for i := len(p.bindings) - 1; i >= 0; i-- {
		if p.bindings[i].prefix == prefix {
			return p.bindings[i].uri, true
		}
	}
	if prefix == "xml" {
		return xmlNamespace, true
	}
	return "", false
}

func (p *xmlParser) endElement(start, base int) *xmlError {
	if len(p.open) == base {
		return &xmlError{"asynchronous entity", start}
	}
	if p.open[len(p.open)-1].raw != p.data[start+2:p.nameEnd] {
		return &xmlError{"mismatched tag", start + 2}
	}
	p.finish()
	return nil
}

func (p *xmlParser) finish() {
	last := len(p.open) - 1
	p.handler.endElement(p.open[last].name)
	p.open = p.open[:last]
	for len(p.bindings) > 0 && p.bindings[len(p.bindings)-1].depth > last {
		p.bindings = p.bindings[:len(p.bindings)-1]
	}
}

func (p *xmlParser) declarationName(at int) (t token, ok bool) {
	next := at + 2
	if next == len(p.data) {
		return token{kind: tokenPartial}, false
	}
	if p.data[next] == '[' {
		return token{next: next + 1}, true
	}
	stop := span(p.data, next, func(c byte) bool { return isLetter(c) || c == '_' })
	switch {
	case stop == next:
		return broken(next), false
	case stop == len(p.data):
		return token{kind: tokenPartial}, false
	case !isXMLSpace(p.data[stop]) && p.data[stop] != '%':
		return broken(stop), false
	}
	return token{next: stop}, true
}

func (p *xmlParser) doctype(start int, repeated bool) (next int, failure *xmlError) {
	t, ok := p.declarationName(start)
	if !ok {
		return 0, tokenError(t, start)
	}
	if repeated || p.data[start:t.next] != "<!DOCTYPE" {
		return 0, &xmlError{badSyntax, start}
	}
	at := p.skip(t.next)
	next, t, ok = p.name(at, true)
	if !ok && t.kind == tokenBroken && at < len(p.data) {
		return 0, p.misplaced(at, badSyntax)
	}
	if ok && !isXMLSpace(p.data[next]) && p.data[next] != '[' && p.data[next] != '>' {
		if strings.IndexByte(",)|", p.data[next]) >= 0 {
			at = next
		}
		return 0, p.misplaced(at, badSyntax)
	}
	inside := false
	for at < len(p.data) {
		switch c := p.data[at]; {
		case c == '"' || c == '\'':
			closing := strings.IndexByte(p.data[at+1:], c)
			if closing < 0 {
				return 0, &xmlError{unclosedToken, at}
			}
			p.external = p.external || !inside
			at += closing + 2
		case c == '[' && !inside:
			inside = true
			at++
		case c == ']' && inside:
			inside = false
			at++
		case c == '%' && inside:
			p.external = true
			at++
		case c == '>' && !inside:
			return at + 1, nil
		case c == '<' && inside:
			if at, failure = p.subset(at); failure != nil {
				return 0, failure
			}
		case c == '<':
			return 0, p.misplacedTag(at)
		default:
			size, ok := p.legal(at)
			if !ok {
				return 0, &xmlError{badToken, at}
			}
			at += size
		}
	}
	return 0, &xmlError{noElement, at}
}

func (p *xmlParser) misplacedTag(at int) *xmlError {
	if at+1 < len(p.data) && p.nameStart(at+1) == 0 && p.data[at+1] != '!' && p.data[at+1] != '?' {
		return &xmlError{badToken, at + 1}
	}
	return &xmlError{badSyntax, at}
}

func (p *xmlParser) subset(at int) (next int, failure *xmlError) {
	if !strings.HasPrefix(p.data[at:], "<!") || strings.HasPrefix(p.data[at:], "<!--") {
		if at+1 < len(p.data) && p.data[at+1] != '?' && p.data[at+1] != '!' {
			return 0, p.misplacedTag(at)
		}
		return p.miscellaneous(at)
	}
	t, ok := p.declarationName(at)
	if !ok {
		return 0, tokenError(t, at)
	}
	kind := p.data[at+2 : t.next]
	if kind != "ENTITY" && kind != "ELEMENT" && kind != "ATTLIST" && kind != "NOTATION" {
		return 0, &xmlError{badSyntax, at}
	}
	start := p.skip(t.next)
	var literals []string
	for next = start; next < len(p.data) && p.data[next] != '>'; next++ {
		if c := p.data[next]; c == '"' || c == '\'' {
			closing := strings.IndexByte(p.data[next+1:], c)
			if closing < 0 {
				return 0, &xmlError{unclosedToken, next}
			}
			literals = append(literals, p.data[next+1:next+1+closing])
			next += closing + 1
		}
	}
	if next == len(p.data) {
		return 0, &xmlError{noElement, next}
	}
	if stop, _, ok := p.name(start, false); ok && kind == "ENTITY" && len(literals) > 0 {
		name := p.data[start:stop]
		if _, known := p.entities[name]; !known {
			p.entities[name] = p.entityValue(literals[0])
			switch form := p.skip(stop); {
			case p.data[form] == '"' || p.data[form] == '\'':
			case strings.Contains(p.data[strings.LastIndexAny(p.data[:next], `"'`)+1:next], "NDATA"):
				p.outer[name] = "binary entity"
			default:
				p.outer[name] = externalEntity
			}
		}
	}
	return next + 1, nil
}

func (p *xmlParser) entityValue(literal string) string {
	inner := xmlScanner{data: literal}
	var b strings.Builder
	for at := 0; at < len(literal); at++ {
		if strings.HasPrefix(literal[at:], "&#") {
			if t := inner.reference(at); t.kind == tokenCharacter {
				if text, ok := characterReference(literal[at:t.next]); ok {
					b.WriteString(text)
					at = t.next - 1
					continue
				}
			}
		}
		b.WriteByte(literal[at])
	}
	return b.String()
}
