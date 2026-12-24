package feedparser

import (
	"encoding/base64"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type element struct {
	name   string
	text   bool
	pieces []string
}

type context struct {
	fields map[string]any
	depths map[string]int
}

type namespaceUse struct {
	name, value string
}

type scope struct {
	base string
	lang string
}

type parser struct {
	channel *context
	entries []*context
	source  *context
	content map[string]any
	version string

	namespaces []namespaceUse
	prefixes   map[string]string
	elements   []element
	scopes     []scope
	base, lang string

	inFeed, inEntry, inSource, inImage, inTextInput bool
	inAuthor, inContributor, inPublisher            bool
	inContent, svg, depth, titleDepth               int
	hasContent, guidIsLink                          bool
	summaryKey                                      string

	decode func(text, contentType string) string
	quote  func(value string) string
}

func newContext() *context {
	return &context{fields: map[string]any{}, depths: map[string]int{}}
}

func newParser() *parser {
	return &parser{
		channel: newContext(), source: newContext(), content: map[string]any{},
		prefixes: map[string]string{}, titleDepth: -1,
	}
}

var keyAliases = map[string]string{
	"channel": "feed", "items": "entries", "guid": "id", "date": "updated", "date_parsed": "updated_parsed",
	"description": "summary", "description_detail": "summary_detail", "url": "href",
	"modified": "updated", "modified_parsed": "updated_parsed",
	"issued": "published", "issued_parsed": "published_parsed",
	"copyright": "rights", "copyright_detail": "rights_detail",
	"tagline": "subtitle", "tagline_detail": "subtitle_detail",
}

func aliased(key string) string {
	if name, ok := keyAliases[key]; ok {
		return name
	}
	return key
}

func (c *context) set(key string, value any) {
	c.fields[aliased(key)] = value
}

func (c *context) setDefault(key string, value any) any {
	key = aliased(key)
	if found, ok := c.fields[key]; ok {
		return found
	}
	c.fields[key] = value
	return value
}

func (p *parser) current() *context {
	switch {
	case p.inSource:
		return p.source
	case p.inImage && p.channel.fields["image"] != nil:
		return p.section("image")
	case p.inTextInput:
		if _, ok := p.channel.fields["textinput"]; !ok {
			raise(fault.KeyError, "'textinput'")
		}
		return p.section("textinput")
	case p.inEntry:
		return p.entries[len(p.entries)-1]
	}
	return p.channel
}

func (p *parser) section(name string) *context {
	fields, ok := p.channel.fields[name].(map[string]any)
	if !ok {
		raise(attributeError, "'str' object has no attribute 'setdefault'")
	}
	return &context{fields: fields, depths: map[string]int{}}
}

func (p *parser) trackNamespace(prefix, uri string) {
	key := strings.ToLower(uri)
	if p.version == "" {
		switch {
		case prefix == "" && key == "http://my.netscape.com/rdf/simple/0.9/":
			p.version = "rss090"
		case key == "http://purl.org/rss/1.0/":
			p.version = "rss10"
		case key == "http://www.w3.org/2005/atom":
			p.version = "atom10"
		}
	}
	if strings.Contains(key, "backend.userland.com/rss") {
		uri = "http://backend.userland.com/rss"
		key = uri
	}
	name := prefix
	if known, ok := knownNamespaces[key]; ok {
		if prefix != "" {
			p.prefixes[prefix] = known
		}
		name = known
	}
	for i := range p.namespaces {
		if p.namespaces[i].name == name {
			p.namespaces[i].value = uri
			return
		}
	}
	p.namespaces = append(p.namespaces, namespaceUse{name, uri})
}

func attributeMap(attrs []attribute) map[string]string {
	result := make(map[string]string, len(attrs))
	for _, attr := range attrs {
		result[attr.name] = attr.value
	}
	return result
}

func first(attrs map[string]string, names ...string) (value string, ok bool) {
	for _, name := range names {
		if value, ok = attrs[name]; ok {
			return value, true
		}
	}
	return "", false
}

func (p *parser) enterScope(tag string, attrs map[string]string) {
	base, _ := first(attrs, "xml:base", "base")
	if base == "" {
		base = p.base
	}
	if p.base == "" {
		p.base = joinURI("", base)
	} else if joined := safeAbsoluteURI(p.base, base); joined != "" {
		p.base = joined
	}
	lang, declared := first(attrs, "xml:lang", "lang")
	if !declared {
		lang = p.lang
	}
	if lang != "" && (tag == "feed" || tag == "rss") {
		p.channel.set("language", strings.ReplaceAll(lang, "_", "-"))
	}
	p.lang = lang
	p.scopes = append(p.scopes, scope{p.base, lang})
}

func (p *parser) leaveScope() {
	if last := len(p.scopes) - 1; last >= 0 {
		p.scopes = p.scopes[:last]
		if last > 0 {
			outer := p.scopes[last-1]
			if outer.base != "" {
				p.base = outer.base
			}
			p.lang = outer.lang
		}
	}
	p.depth--
}

func (p *parser) contentType(fallback string) string {
	if value, ok := p.content["type"].(string); ok {
		return value
	}
	return fallback
}

func (p *parser) method(tag string) (name, prefix string) {
	prefix, suffix, found := strings.Cut(tag, ":")
	if !found {
		prefix, suffix = "", tag
	}
	if known, ok := p.prefixes[prefix]; ok {
		prefix = known
	}
	if prefix != "" {
		prefix += "_"
	}
	return prefix + suffix, prefix
}

func (p *parser) startTag(tag string, attrs []attribute) {
	p.depth++
	for i, attr := range attrs {
		attrs[i].name = strings.ToLower(attr.name)
		attrs[i].value = normalValue(attrs[i].name, attr.value)
	}
	fields := attributeMap(attrs)
	p.enterScope(tag, fields)
	for _, attr := range attrs {
		if prefix, ok := strings.CutPrefix(attr.name, "xmlns:"); ok {
			p.trackNamespace(prefix, attr.value)
		} else if attr.name == "xmlns" {
			p.trackNamespace("", attr.value)
		}
	}
	if p.inContent != 0 && !strings.HasSuffix(p.contentType("xml"), "xml") {
		if tag == "xhtml:div" || tag == "div" {
			return
		}
		p.content["type"] = xhtmlType
	}
	if p.inContent != 0 && p.contentType("") == xhtmlType {
		p.inlineTag(tag, attrs)
		return
	}
	name, prefix := p.method(tag)
	if prefix == "" {
		switch tag {
		case "title", "link", "description":
		case "name":
			p.inImage = false
		case "url", "href", "width", "height":
			p.inTextInput = false
		default:
			p.inImage, p.inTextInput = false, false
		}
	}
	handler, ok := startHandlers[name]
	if ok && p.handles(func() { handler(p, fields) }) {
		return
	}
	if len(fields) == 0 {
		p.push(name, true)
		return
	}
	p.current().set(name, anyValues(fields))
}

func (p *parser) handles(call func()) (handled bool) {
	defer func() {
		switch failure := recover().(type) {
		case nil:
		case raised:
			if failure.kind != attributeError {
				panic(failure)
			}
			handled = false
		default:
			panic(failure)
		}
	}()
	call()
	return true
}

func anyValues(fields map[string]string) map[string]any {
	result := make(map[string]any, len(fields))
	for key, value := range fields {
		result[key] = value
	}
	return result
}

func (p *parser) inlineTag(tag string, attrs []attribute) {
	if prefix, local, ok := strings.Cut(tag, ":"); ok {
		tag = local
		namespace := ""
		for _, used := range p.namespaces {
			if used.name == prefix {
				namespace = used.value
			}
		}
		if tag == "math" && namespace == mathNamespace || tag == "svg" && namespace == svgNamespace {
			attrs = append(attrs, attribute{"xmlns", namespace})
		}
	}
	if tag == "svg" {
		p.svg++
	}
	var b strings.Builder
	b.WriteString("<" + tag)
	for _, attr := range attrs {
		b.WriteString(" " + attr.name + `="` + p.quote(attr.value) + `"`)
	}
	p.literal(b.String() + ">")
}

func (p *parser) endTag(tag string) {
	name, prefix := p.method(tag)
	if strings.TrimPrefix(name, prefix) == "svg" && p.svg > 0 {
		p.svg--
	}
	handler, ok := endHandlers[name]
	if !ok || p.svg > 0 || !p.handles(func() { handler(p) }) {
		p.pop(name)
	}
	if p.inContent != 0 && !strings.HasSuffix(p.contentType("xml"), "xml") {
		if tag == "xhtml:div" || tag == "div" {
			return
		}
		p.content["type"] = xhtmlType
	}
	if p.inContent != 0 && p.contentType("") == xhtmlType {
		p.literal("</" + tag[strings.LastIndexByte(tag, ':')+1:] + ">")
	}
	p.leaveScope()
}

func (p *parser) literal(text string) {
	if last := len(p.elements) - 1; last >= 0 {
		p.elements[last].pieces = append(p.elements[last].pieces, text)
	}
}

func (p *parser) data(text string) {
	if p.contentType("") == xhtmlType {
		text = textEscapes.Replace(text)
	}
	p.literal(text)
}

func (p *parser) charRef(ref string) {
	if len(p.elements) == 0 {
		return
	}
	ref = strings.ToLower(ref)
	switch ref {
	case "34", "38", "39", "60", "62", "x22", "x26", "x27", "x3c", "x3e":
		p.literal("&#" + ref + ";")
		return
	}
	digits, base := ref, 10
	if ref[0] == 'x' {
		digits, base = ref[1:], 16
	}
	code, err := strconv.ParseInt(digits, base, 64)
	switch {
	case err != nil || code > 1<<31-1:
		raise(fault.OverflowError, "Python int too large to convert to C int")
	case code > utf8.MaxRune:
		raise(fault.ValueError, "chr() arg not in range(0x110000)")
	case !utf8.ValidRune(rune(code)):
		raise(fault.UnicodeEncodeError, `'utf-8' codec can't encode character '\u`+
			strconv.FormatInt(code, 16)+`' in position 0: surrogates not allowed`)
	}
	p.literal(string(rune(code)))
}

func (l *looseParser) entityRef(ref string) {
	text, known := l.entities[ref]
	if _, plain := predefined(ref); plain || !known {
		if code, ok := entityCodes[ref]; ok && !plain {
			l.literal(string(code))
			return
		}
		l.literal("&" + ref + ";")
		return
	}
	if strings.HasPrefix(text, "&#") && strings.HasSuffix(text, ";") {
		text = "&" + text + ";"
	}
	l.literal(text)
}

func (p *parser) push(name string, text bool) {
	p.elements = append(p.elements, element{name: name, text: text})
}

func (p *parser) unwrapDivision(pieces []string) []string {
	blank := func(piece string) bool { return pytext.Strip(piece) == "" }
	for len(pieces) > 1 && blank(pieces[len(pieces)-1]) {
		pieces = pieces[:len(pieces)-1]
	}
	for len(pieces) > 1 && blank(pieces[0]) {
		pieces = pieces[1:]
	}
	if len(pieces) == 0 || pieces[len(pieces)-1] != "</div>" ||
		pieces[0] != "<div>" && !strings.HasPrefix(pieces[0], "<div ") {
		return pieces
	}
	depth := 0
	for _, piece := range pieces[:len(pieces)-1] {
		if strings.HasPrefix(piece, "</") {
			if depth--; depth == 0 {
				return pieces
			}
		} else if strings.HasPrefix(piece, "<") && !strings.HasSuffix(piece, "/>") {
			depth++
		}
	}
	return pieces[1 : len(pieces)-1]
}

var (
	relativeElements = words("link id wfw_comment wfw_commentrss docs url href comments icon logo")
	markupElements   = words("content copyright description info rights subtitle summary tagline title")

	closingTag  = regexp.MustCompile(`</([` + wordClass + `]+)>`)
	anyTag      = regexp.MustCompile(`</?([` + wordClass + `]+)`)
	anyEntity   = regexp.MustCompile(`&#?[` + wordClass + `]+;`)
	namedEntity = regexp.MustCompile(`&([` + wordClass + `]+);`)
	brokenQuery = regexp.MustCompile(`&([A-Za-z0-9_]+);`)
)

func looksLikeHTML(text string) bool {
	if !closingTag.MatchString(text) && !anyEntity.MatchString(text) {
		return false
	}
	for _, match := range anyTag.FindAllStringSubmatch(text, -1) {
		if !acceptableElements[pytext.Lower(match[1])] {
			return false
		}
	}
	for _, match := range namedEntity.FindAllStringSubmatch(text, -1) {
		if _, ok := entityCodes[match[1]]; !ok {
			return false
		}
	}
	return true
}

func mapContentType(kind string) string {
	switch kind = pytext.Lower(kind); kind {
	case "text", "plain":
		return plainType
	case "html":
		return htmlType
	case "xhtml":
		return xhtmlType
	}
	return kind
}

func isHTML(kind string) bool {
	kind = mapContentType(kind)
	return kind == xhtmlType || kind == htmlType
}

func fixEncoding(text string) string {
	narrow := make([]byte, 0, len(text))
	ascii := true
	for _, r := range text {
		if r > 0xff {
			narrow = nil
			break
		}
		ascii = ascii && r < utf8.RuneSelf
		narrow = append(narrow, byte(r))
	}
	if ascii && narrow != nil {
		return text
	}
	if narrow != nil && utf8.Valid(narrow) {
		text = string(narrow)
	}
	return strings.Map(func(r rune) rune {
		if mapped, ok := windowsRunes[r]; ok {
			return mapped
		}
		return r
	}, text)
}

func decodeBase64(text string) (decoded string, ok bool) {
	symbols := make([]byte, 0, len(text))
	padding, padded := 0, false
	for i := 0; i < len(text) && !padded; i++ {
		c := text[i]
		if isAlnum(c) || c == '+' || c == '/' {
			symbols = append(symbols, c)
			padding = 0
		} else if c == '=' {
			padding++
			padded = len(symbols)%4 >= 2 && len(symbols)%4+padding >= 4
		}
	}
	if len(symbols)%4 != 0 && !padded {
		return "", false
	}
	data, err := base64.RawStdEncoding.DecodeString(string(symbols))
	return string(data), err == nil && utf8.Valid(data)
}

func (p *parser) pop(name string) (value string, ok bool) {
	last := len(p.elements) - 1
	if last < 0 || p.elements[last].name != name {
		return "", false
	}
	found := p.elements[last]
	p.elements = p.elements[:last]
	if p.version == "atom10" && p.contentType("text") == xhtmlType {
		found.pieces = p.unwrapDivision(found.pieces)
	}
	output := pytext.Strip(strings.Join(found.pieces, ""))
	if !found.text {
		return output, true
	}
	encoded := p.content["base64"] == true
	if encoded {
		if decoded, ok := decodeBase64(output); ok {
			output = decoded
		}
	}
	if relativeElements[name] && output != "" && (name != "id" || p.guidIsLink) {
		output = joinURI(p.base, output)
	}
	if !encoded && p.decode != nil {
		output = p.decode(output, p.contentType("xml"))
	}
	if !strings.HasPrefix(p.version, "atom") && p.contentType("") == plainType && looksLikeHTML(output) {
		p.content["type"] = htmlType
	}
	delete(p.content, "base64")
	if kind := p.contentType(htmlType); isHTML(kind) && markupElements[name] {
		output = sanitizeHTML(resolveRelativeURIs(output, p.base, kind), kind)
	}
	output = fixEncoding(output)
	p.store(name, output)
	return output, true
}

func (p *parser) store(name, output string) {
	if name == "category" || name == "tags" || name == "itunes_keywords" ||
		name == "title" && p.titleDepth > -1 && p.titleDepth <= p.depth {
		return
	}
	switch {
	case p.inEntry && !p.inSource:
		p.storeInEntry(name, output)
	case p.inFeed || p.inSource:
		target := p.current()
		if name == "description" {
			name = "subtitle"
		}
		target.set(name, output)
		if name == "link" {
			output = brokenQuery.ReplaceAllString(output, "&$1")
			target.set(name, output)
			setLastLink(target, output)
		} else if p.inContent != 0 {
			target.set(name+"_detail", p.detail(output))
		}
	}
}

func (p *parser) storeInEntry(name, output string) {
	entry := p.entries[len(p.entries)-1]
	switch name {
	case "content":
		list, ok := entry.setDefault(name, []any{}).([]any)
		if !ok {
			raise(attributeError, "'str' object has no attribute 'append'")
		}
		entry.set(name, append(list, p.detail(output)))
	case "link":
		if p.inImage {
			return
		}
		output = brokenQuery.ReplaceAllString(strings.ReplaceAll(output, "&amp;", "&"), "&$1")
		entry.set(name, output)
		if output != "" {
			setLastLink(entry, output)
		}
	default:
		if name == "description" {
			name = "summary"
		}
		if depth, known := entry.depths[name]; !known || p.depth <= depth {
			entry.depths[name] = p.depth
			entry.set(name, output)
		}
		if p.inContent != 0 {
			entry.set(name+"_detail", p.detail(output))
		}
	}
}

func setLastLink(target *context, uri string) {
	links, ok := target.fields["links"]
	if !ok {
		raise(fault.KeyError, "'links'")
	}
	list, ok := links.([]any)
	if !ok {
		raise(fault.TypeError, "'str' object does not support item assignment")
	}
	if len(list) == 0 {
		raise(indexError, "list index out of range")
	}
	list[len(list)-1].(map[string]any)["href"] = uri
}

func (p *parser) detail(value string) map[string]any {
	detail := maps.Clone(p.content)
	detail["value"] = value
	return detail
}

func (p *parser) pushContent(name string, attrs map[string]string, fallback string, text bool) {
	p.inContent++
	p.lang = strings.ReplaceAll(p.lang, "_", "-")
	kind, ok := attrs["type"]
	if !ok {
		kind = fallback
	}
	kind = mapContentType(kind)
	p.content = map[string]any{"type": kind, "language": nil, "base": p.base}
	if p.lang != "" {
		p.content["language"] = p.lang
	}
	p.content["base64"] = attrs["mode"] == "base64" || !strings.HasPrefix(kind, "text/") &&
		!strings.HasSuffix(kind, "+xml") && !strings.HasSuffix(kind, "/xml")
	p.push(name, text)
}

func (p *parser) popContent(name string) (value string, ok bool) {
	value, ok = p.pop(name)
	p.inContent--
	p.content = map[string]any{}
	return value, ok
}

func intValue(value string, ok bool) int {
	if !ok {
		raise(fault.TypeError, "int() argument must be a string, a bytes-like object or a real number, not 'NoneType'")
	}
	number, err := strconv.Atoi(pyrepr.ASCIIDigits(pytext.Strip(value)))
	if err != nil {
		return 0
	}
	return number
}
