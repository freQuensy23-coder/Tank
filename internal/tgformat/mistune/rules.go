package mistune

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type rule int

const (
	noRule rule = iota
	fencedCode
	indentCode
	atxHeading
	setextHeading
	thematicBreak
	blockQuote
	listMarker
	refLink
	rawHTML
	blockHTML
	blankLines
)

type match struct {
	rule       rule
	start, end int
	spaces     string
	marker     string
	text       string
}

const plainIndent = 3

var (
	leafRules      = []rule{fencedCode, indentCode, atxHeading, setextHeading, thematicBreak, refLink, rawHTML, blankLines}
	containerRules = []rule{
		fencedCode, indentCode, atxHeading, setextHeading, thematicBreak, blockQuote, listMarker, refLink, rawHTML, blankLines,
	}
	quoteBreakRules = []rule{blankLines, thematicBreak, fencedCode, listMarker, blockHTML}
	listBreakRules  = []rule{thematicBreak, fencedCode, atxHeading, blockQuote, blockHTML, listMarker}
)

var (
	preTags   = []string{"pre", "script", "style", "textarea"}
	blockTags = []string{
		"address", "article", "aside", "base", "basefont", "blockquote", "body", "caption", "center", "col",
		"colgroup", "dd", "details", "dialog", "dir", "div", "dl", "dt", "fieldset", "figcaption", "figure",
		"footer", "form", "frame", "frameset", "h1", "h2", "h3", "h4", "h5", "h6", "head", "header", "hr", "html",
		"iframe", "legend", "li", "link", "main", "menu", "menuitem", "meta", "nav", "noframes", "ol", "optgroup",
		"option", "p", "param", "section", "source", "summary", "table", "tbody", "td", "tfoot", "th", "thead",
		"title", "tr", "track", "ul",
	}
)

const (
	space      = `[\s\x0b\x1c-\x1f\x85\p{Z}]`
	attributes = `(?:` + space + `+[A-Za-z_:][A-Za-z0-9_.:-]*(?:` + space + `*=` + space +
		`*(?:[^ !"'=<>` + "`" + `]+|'[^']*?'|"[^"]*?"))?)*`
	tagName = `[A-Za-z][A-Za-z0-9-]*`
)

var (
	openTagEnd  = regexp.MustCompile(`^` + attributes + `[ \t]*>[ \t]*(?:\n|$)`)
	closeTagEnd = regexp.MustCompile(`^[ \t]*>[ \t]*(?:\n|$)`)
	htmlOpening = regexp.MustCompile(`^(?:</?` + tagName + `|<!--|<\?|<![A-Z]|<!\[CDATA\[)`)
)

func lineStart(s string, pos int) bool {
	return pos == 0 || pos <= len(s) && s[pos-1] == '\n'
}

func search(s string, pos int, rules []rule) (match, bool) {
	for pos < len(s) {
		if m, ok := matchAt(s, pos, rules, plainIndent); ok {
			return m, true
		}
		pos = nextLine(s, pos)
	}
	return match{}, false
}

func matchAt(s string, pos int, rules []rule, indent int) (match, bool) {
	if !lineStart(s, pos) {
		return match{}, false
	}
	for _, r := range rules {
		if m, ok := matchRule(r, s, pos, indent); ok {
			m.rule, m.start = r, pos
			return m, true
		}
	}
	return match{}, false
}

func matchRule(r rule, s string, pos, indent int) (match, bool) {
	end := contentEnd(s, pos)
	line := between(s, pos, end)
	switch r {
	case blankLines:
		end = blankRun(s, pos)
		return match{end: end}, end > pos
	case indentCode:
		return match{end: end}, isIndentCode(line)
	}
	spaces := runLength(line, 0, ' ')
	if spaces > indent {
		return match{}, false
	}
	m := match{end: end, spaces: line[:spaces]}
	body := line[spaces:]
	ok := false
	switch r {
	case fencedCode:
		m.marker, m.text, ok = matchFence(body)
	case atxHeading:
		m.marker, m.text, ok = matchATX(body)
	case setextHeading:
		m.marker, ok = matchSetext(body)
	case thematicBreak:
		ok = matchThematic(body)
	case blockQuote:
		ok = strings.HasPrefix(body, ">")
	case listMarker:
		m.marker, m.text, ok = matchListMarker(body)
	case refLink:
		m.text, m.end, ok = matchRefLink(s, pos+spaces)
	case rawHTML:
		m.marker = htmlOpening.FindString(body)
		m.end, ok = pos+spaces+len(m.marker), m.marker != ""
	case blockHTML:
		m.marker, m.end, ok = matchBlockHTML(s, pos+spaces)
	}
	return m, ok
}

func blankRun(s string, pos int) int {
	for {
		end := pos
		for end < len(s) && strings.IndexByte(" \t\v\f", s[end]) >= 0 {
			end++
		}
		if end >= len(s) || s[end] != '\n' {
			return pos
		}
		pos = end + 1
	}
}

func isIndentCode(line string) bool {
	if len(line) > 4 && strings.HasPrefix(line, "    ") {
		return true
	}
	spaces := runLength(line, 0, ' ')
	return spaces+1 < len(line) && line[spaces] == '\t'
}

func matchFence(body string) (marker, info string, ok bool) {
	if body == "" || body[0] != '`' && body[0] != '~' {
		return "", "", false
	}
	size := runLength(body, 0, body[0])
	return body[:size], strings.TrimLeft(body[size:], " \t"), size >= 3
}

func matchATX(body string) (marker, text string, ok bool) {
	size := runLength(body, 0, '#')
	if size < 1 || size > 6 {
		return "", "", false
	}
	text = body[size:]
	return body[:size], text, text == "" || isBlank(text[0])
}

func matchSetext(body string) (marker string, ok bool) {
	size := 0
	for size < len(body) && (body[size] == '=' || body[size] == '-') {
		size++
	}
	if size == 0 || strings.Trim(body[size:], " \t") != "" {
		return "", false
	}
	return body[size-1 : size], true
}

func matchThematic(body string) bool {
	if body == "" || strings.IndexByte("-_*", body[0]) < 0 {
		return false
	}
	return strings.Trim(body, body[:1]+" \t") == "" && strings.Count(body, body[:1]) >= 3
}

func matchListMarker(body string) (marker, text string, ok bool) {
	size := 0
	if body != "" && strings.IndexByte("*+-", body[0]) >= 0 {
		size = 1
	} else {
		size = numberedMarker(body)
	}
	if size == 0 {
		return "", "", false
	}
	text = body[size:]
	return body[:size], text, text == "" || isBlank(text[0])
}

func numberedMarker(body string) int {
	pos, digits := 0, 0
	for pos < len(body) && digits < 9 {
		r, size := utf8.DecodeRuneInString(body[pos:])
		if !unicode.IsDigit(r) {
			break
		}
		pos += size
		digits++
	}
	if digits == 0 || pos >= len(body) || body[pos] != '.' && body[pos] != ')' {
		return 0
	}
	return pos + 1
}

func matchRefLink(s string, pos int) (label string, end int, ok bool) {
	if pos >= len(s) || s[pos] != '[' {
		return "", 0, false
	}
	closing := labelEnd(s, pos+1)
	if closing < 0 || !strings.HasPrefix(s[closing:], "]:") {
		return "", 0, false
	}
	return s[pos+1 : closing], closing + 2, true
}

func matchBlockHTML(s string, pos int) (marker string, end int, ok bool) {
	body := between(s, pos, contentEnd(s, pos))
	marker = htmlOpening.FindString(body)
	end = pos + len(marker)
	name := strings.TrimPrefix(strings.TrimPrefix(marker, "<"), "/")
	if marker == "" || name == "" || !isLetter(name[0]) {
		return marker, end, marker != ""
	}
	if !slices.Contains(blockTags, name) && !slices.Contains(preTags, name) {
		return "", 0, false
	}
	switch {
	case end >= len(s):
		return marker, end, true
	case s[end] == '\n':
		return marker, end + 1, true
	case isBlank(s[end]):
		return marker, skipBlanks(s, end), true
	}
	return "", 0, false
}
