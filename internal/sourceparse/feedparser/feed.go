package feedparser

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type Feed struct {
	Version string
	Problem string
	Entries []map[string]any
}

type raised struct {
	kind fault.Kind
	text string
}

const (
	attributeError = fault.Kind("AttributeError")
	indexError     = fault.Kind("IndexError")
)

func raise(kind fault.Kind, text string) {
	panic(raised{kind, text})
}

func Parse(payload []byte) (feed Feed, err error) {
	if len(payload) == 0 {
		return Feed{}, nil
	}
	defer func() {
		switch failure := recover().(type) {
		case nil:
		case raised:
			err = fault.Wrap(failure.kind, nil, "%s", failure.text)
		default:
			panic(failure)
		}
	}()
	text, problem := convertToUTF8(payload)
	version, text, entities := replaceDoctype(text)
	strict := newStrictParser()
	parser := strict.parser
	if failure := parseXML(text, strict); failure != "" {
		problem = failure
		parser = parseLoose(text, entities)
	}
	if version == "" {
		version = parser.version
	}
	feed = Feed{Version: version, Problem: problem, Entries: make([]map[string]any, len(parser.entries))}
	for i, entry := range parser.entries {
		feed.Entries[i] = entry.fields
	}
	return feed, nil
}

type strictParser struct {
	parser   *parser
	declared []attribute
}

func newStrictParser() *strictParser {
	s := &strictParser{parser: newParser()}
	s.parser.quote = func(value string) string {
		return strings.NewReplacer("&", "&amp;", ">", "&gt;", "<", "&lt;", `"`, "&quot;").Replace(value)
	}
	return s
}

func (s *strictParser) mapPrefix(prefix, uri string) {
	if uri == "" {
		return
	}
	s.parser.trackNamespace(prefix, uri)
	if prefix != "" && uri == xlinkNamespace {
		s.declared = setAttribute(s.declared, "xmlns:"+prefix, uri)
	}
}

func (s *strictParser) qualified(name xmlName, normalize bool) string {
	space := name.space
	key := strings.ToLower(space)
	if normalize && strings.Contains(key, "backend.userland.com/rss") {
		space = "http://backend.userland.com/rss"
		key = space
	}
	if prefix := knownNamespaces[key]; prefix != "" {
		return strings.ToLower(prefix) + ":" + strings.ToLower(name.local)
	}
	if space != "" {
		for _, used := range s.parser.namespaces {
			if used.name != "" && used.value == space {
				return strings.ToLower(used.name + ":" + name.local)
			}
		}
	}
	return strings.ToLower(name.local)
}

func (s *strictParser) startElement(name xmlName, attrs []xmlAttribute) {
	merged := s.declared
	s.declared = nil
	if name.space == mathNamespace && strings.EqualFold(name.local, "math") ||
		name.space == svgNamespace && strings.EqualFold(name.local, "svg") {
		merged = setAttribute(merged, "xmlns", name.space)
	}
	for _, attr := range attrs {
		local := attr.name.local
		if prefix := knownNamespaces[strings.ToLower(attr.name.space)]; prefix != "" {
			local = prefix + ":" + local
		}
		merged = setAttribute(merged, strings.ToLower(local), attr.value)
	}
	for _, attr := range attrs {
		local := attr.name.local
		if attr.name.prefix != "" {
			local = attr.name.prefix + ":" + local
		}
		merged = setAttribute(merged, strings.ToLower(local), attr.value)
	}
	s.parser.startTag(s.qualified(name, true), merged)
}

func (s *strictParser) endElement(name xmlName) {
	s.parser.endTag(s.qualified(name, false))
}

func (s *strictParser) characters(text string) {
	s.parser.data(text)
}

type looseParser struct {
	sgmlParser
	*parser
	entities map[string]string
}

func parseLoose(text string, entities map[string]string) *parser {
	loose := &looseParser{parser: newParser(), entities: entities}
	loose.sgmlParser = sgmlParser{handler: loose, closes: true}
	loose.decode = decodeEntities
	loose.quote = func(value string) string { return strings.ReplaceAll(value, `"`, "&quot;") }
	loose.feed(expandShortTags(text))
	return loose.parser
}

func (l *looseParser) startTag(tag string, attrs []attribute) {
	for i, attr := range attrs {
		attrs[i].value = strings.ReplaceAll(normalValue(attr.name, attr.value), "&amp;", "&")
	}
	l.parser.startTag(tag, attrs)
}

func (l *looseParser) endTag(tag string) {
	l.parser.endTag(tag)
}

func (l *looseParser) data(text string) {
	l.parser.data(text)
}

func (l *looseParser) comment(string) {}

func (l *looseParser) instruction(string) {}

func (l *looseParser) declaration(string) {}

func (l *looseParser) parseDeclaration(at int) int {
	raw := l.raw
	if section, ok := strings.CutPrefix(raw[at:], "<![CDATA["); ok {
		closing := strings.Index(section, "]]>")
		if closing < 0 {
			return len(raw)
		}
		l.literal(textEscapes.Replace(section[:closing]))
		return at + closing + len("<![CDATA[]]>")
	}
	closing := strings.IndexByte(raw[at:], '>')
	if closing < 0 {
		return unfinished
	}
	return at + closing + 1
}

var (
	quotedReferences = strings.NewReplacer("&#60;", "&lt;", "&#x3c;", "&lt;", "&#x3C;", "&lt;",
		"&#62;", "&gt;", "&#x3e;", "&gt;", "&#x3E;", "&gt;", "&#38;", "&amp;", "&#x26;", "&amp;",
		"&#34;", "&quot;", "&#x22;", "&quot;", "&#39;", "&apos;", "&#x27;", "&apos;")
	textEscapes = strings.NewReplacer("&", "&amp;", ">", "&gt;", "<", "&lt;")
)

func decodeEntities(text, contentType string) string {
	if !strings.Contains(text, "&") {
		return text
	}
	text = quotedReferences.Replace(text)
	if strings.HasSuffix(contentType, "xml") {
		return text
	}
	for _, pair := range [][2]string{
		{"&lt;", "<"}, {"&gt;", ">"}, {"&amp;", "&"}, {"&quot;", `"`}, {"&apos;", "'"},
		{"&#x2f;", "/"}, {"&#x2F;", "/"},
	} {
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}
