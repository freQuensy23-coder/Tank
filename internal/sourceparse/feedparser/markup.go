package feedparser

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const (
	xhtmlType = "application/xhtml+xml"
	htmlType  = "text/html"
	plainType = "text/plain"
)

const (
	spaceClass = `\s\x0b\x1c-\x1f\x{85}\p{Z}`
	wordClass  = `\p{L}\p{N}_`
)

var (
	shortTag   = regexp.MustCompile(`<([^<>` + spaceClass + `]+?)[` + spaceClass + `]*/>`)
	slashes    = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+,\-.]*://)(/*)`)
	numericEnd = strings.NewReplacer("&#39;", "'", "&#34;", `"`)
)

type markupWriter struct {
	sgmlParser
	pieces strings.Builder
}

func newMarkupWriter(handler sgmlHandler, contentType string) markupWriter {
	return markupWriter{sgmlParser: sgmlParser{handler: handler, closes: contentType == xhtmlType}}
}

func expandShortTags(text string) string {
	text = escapeUnknownDeclarations(text)
	text = shortTag.ReplaceAllStringFunc(text, func(match string) string {
		tag := shortTag.FindStringSubmatch(match)[1]
		if voidElements[tag] {
			return "<" + tag + " />"
		}
		return "<" + tag + "></" + tag + ">"
	})
	return numericEnd.Replace(text)
}

func escapeUnknownDeclarations(text string) string {
	var b strings.Builder
	for {
		at := strings.Index(text, "<!")
		if at < 0 {
			b.WriteString(text)
			return b.String()
		}
		rest := text[at+2:]
		b.WriteString(text[:at])
		if strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "[") ||
			len(rest) >= 7 && strings.EqualFold(rest[:7], "DOCTYPE") {
			b.WriteString("<!")
		} else {
			b.WriteString("&lt;!")
		}
		text = rest
	}
}

func normalAttributes(attrs []attribute) []attribute {
	unique := make([]attribute, 0, len(attrs))
	for _, attr := range attrs {
		attr.name = pytext.Lower(attr.name)
		unique = setAttribute(unique, attr.name, attr.value)
	}
	for i, attr := range unique {
		unique[i].value = normalValue(attr.name, attr.value)
	}
	slices.SortStableFunc(unique, func(a, b attribute) int { return cmp.Compare(a.name, b.name) })
	return unique
}

func normalValue(name, value string) string {
	if name == "rel" || name == "type" {
		return pytext.Lower(value)
	}
	return value
}

func setAttribute(attrs []attribute, name, value string) []attribute {
	for i := range attrs {
		if attrs[i].name == name {
			attrs[i].value = value
			return attrs
		}
	}
	return append(attrs, attribute{name, value})
}

func attributeValue(attrs []attribute, name string) (value string, ok bool) {
	for i := len(attrs) - 1; i >= 0; i-- {
		if attrs[i].name == name {
			return attrs[i].value, true
		}
	}
	return "", false
}

var attributeEscapes = strings.NewReplacer(">", "&gt;", "<", "&lt;", `"`, "&quot;")

func escapeBareAmpersands(text string) string {
	if !strings.Contains(text, "&") {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		b.WriteByte(text[i])
		if text[i] == '&' && !startsReference(text[i+1:]) {
			b.WriteString("amp;")
		}
	}
	return b.String()
}

func startsReference(text string) bool {
	if strings.HasPrefix(text, "#x") {
		stop := span(text, 2, isHex)
		return stop > 2 && strings.HasPrefix(text[stop:], ";")
	}
	numeric := strings.HasPrefix(text, "#")
	if numeric {
		text = text[1:]
	}
	at := 0
	for at < len(text) {
		r, size := utf8.DecodeRuneInString(text[at:])
		if numeric && !unicode.Is(unicode.Nd, r) || !pytext.IsWord(r) {
			break
		}
		at += size
	}
	return at > 0 && strings.HasPrefix(text[at:], ";")
}

func (w *markupWriter) writeStart(tag string, attrs []attribute) {
	w.pieces.WriteString("<" + tag)
	for _, attr := range attrs {
		value := escapeBareAmpersands(attributeEscapes.Replace(attr.value))
		w.pieces.WriteString(" " + attr.name + `="` + value + `"`)
	}
	if voidElements[tag] {
		w.pieces.WriteString(" /")
	}
	w.pieces.WriteString(">")
}

func (w *markupWriter) endTag(tag string) {
	if !voidElements[tag] {
		w.pieces.WriteString("</" + tag + ">")
	}
}

func (w *markupWriter) charRef(ref string) {
	ref = strings.ToLower(ref)
	digits, base := ref, 10
	if ref[0] == 'x' {
		digits, base = ref[1:], 16
	}
	if code, err := strconv.ParseInt(digits, base, 32); err == nil {
		if mapped, ok := windowsRunes[rune(code)]; ok {
			ref = "x" + strconv.FormatInt(int64(mapped), 16)
		}
	}
	w.pieces.WriteString("&#" + ref + ";")
}

func (w *markupWriter) entityRef(ref string) {
	if _, known := entityCodes[ref]; known || ref == "apos" {
		w.pieces.WriteString("&" + ref + ";")
		return
	}
	w.pieces.WriteString("&amp;" + ref)
}

func (w *markupWriter) data(text string) {
	w.pieces.WriteString(text)
}

func (w *markupWriter) comment(text string) {
	w.pieces.WriteString("<!--" + text + "-->")
}

func (w *markupWriter) instruction(text string) {
	w.pieces.WriteString("<?" + text + ">")
}

func (w *markupWriter) declaration(text string) {
	w.pieces.WriteString("<!" + text + ">")
}

func (w *markupWriter) parseDeclaration(at int) int {
	next := w.scanDeclaration(at)
	if next == invalid {
		w.handler.data("&lt;")
		return at + 1
	}
	return next
}

type relativeResolver struct {
	markupWriter
	base string
}

func (r *relativeResolver) startTag(tag string, attrs []attribute) {
	attrs = normalAttributes(attrs)
	for i, attr := range attrs {
		if relativeURIs[tag+":"+attr.name] {
			attrs[i].value = cmp.Or(safeAbsoluteURI(r.base, pytext.Strip(attr.value)), attr.value)
		}
	}
	r.writeStart(tag, attrs)
}

func resolveRelativeURIs(source, base, contentType string) string {
	r := &relativeResolver{base: base}
	r.markupWriter = newMarkupWriter(r, contentType)
	r.feed(expandShortTags(source))
	return r.pieces.String()
}

func joinURI(base, uri string) string {
	joined, err := pyurl.Join(base, slashes.ReplaceAllString(uri, "$1"))
	if err != nil {
		return ""
	}
	return joined
}

func safeAbsoluteURI(base, relative string) string {
	if base == "" {
		return relative
	}
	if relative == "" {
		parts, err := pyurl.Split(base)
		if err != nil || parts.Scheme != "" && !uriSchemes[parts.Scheme] {
			return ""
		}
		return base
	}
	uri := joinURI(base, relative)
	scheme, _, _ := strings.Cut(pytext.Strip(uri), ":")
	if !uriSchemes[scheme] {
		return ""
	}
	return uri
}
