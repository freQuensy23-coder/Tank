package feedparser

import (
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	mathNamespace  = "http://www.w3.org/1998/Math/MathML"
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
)

var (
	styleURL = regexp.MustCompile(
		`url[` + spaceClass + `]*\([` + spaceClass + `]*[^` + spaceClass + `)]+?[` + spaceClass + `]*\)[` + spaceClass + `]*`)
	styleForm = regexp.MustCompile(
		`^([:,;#%.` + spaceClass + `a-zA-Z0-9!]|[` + wordClass + `]-[` + wordClass + `]` +
			`|'[` + spaceClass + wordClass + `]+'|"[` + spaceClass + wordClass + `]+"` +
			`|\([\p{Nd},` + spaceClass + `]+\))*$`)
	styleRule = regexp.MustCompile(
		`[` + spaceClass + `]*[-` + wordClass + `]+[` + spaceClass + `]*:[` + spaceClass + `]*[^:;]*;?`)
	styleProperty = regexp.MustCompile(
		`([-` + wordClass + `]+)[` + spaceClass + `]*:[` + spaceClass + `]*([^:;]*)`)
	styleValue = regexp.MustCompile(
		`^(#[0-9a-f]+|rgb\(\p{Nd}+%?,\p{Nd}*%?,?\p{Nd}*%?\)?` +
			`|\p{Nd}{0,2}\.?\p{Nd}{0,2}(cm|em|ex|in|mm|pc|pt|px|%|,|\))?)$`)

	svgElementNames   = lowered(svgElements)
	svgAttributeNames = lowered(svgAttributes)
)

func lowered(names wordSet) map[string]string {
	result := make(map[string]string, len(names))
	for name := range names {
		if key := strings.ToLower(name); key != name || result[key] == "" {
			result[key] = name
		}
	}
	return result
}

type sanitizer struct {
	markupWriter
	contentType string
	hidden      int
	math, svg   int
}

func sanitizeHTML(source, contentType string) string {
	s := &sanitizer{contentType: contentType}
	s.markupWriter = newMarkupWriter(s, contentType)
	s.feed(expandShortTags(strings.ReplaceAll(source, "<![CDATA[", "&lt;![CDATA[")))
	return strings.ReplaceAll(pytext.Strip(s.pieces.String()), "\r\n", "\n")
}

func hasAttribute(attrs []attribute, name, value string) bool {
	for _, attr := range attrs {
		if attr.name == name && attr.value == value {
			return true
		}
	}
	return false
}

func (s *sanitizer) startTag(tag string, attrs []attribute) {
	accepts := func(name string) (string, bool) { return name, acceptableAttributes[name] }
	if !acceptableElements[tag] || s.svg != 0 {
		attrs = s.enter(tag, attrs)
		if _, drawing := svgElementNames[tag]; s.math != 0 && mathElements[tag] {
			accepts = func(name string) (string, bool) { return name, mathAttributes[name] }
		} else if s.svg != 0 && drawing {
			tag = svgElementNames[tag]
			accepts = func(name string) (string, bool) {
				original, ok := svgAttributeNames[name]
				return original, ok
			}
		} else if !acceptableElements[tag] {
			return
		}
	}
	if s.math != 0 || s.svg != 0 {
		attrs = declareXlink(attrs)
	}
	clean := make([]attribute, 0, len(attrs))
	for _, attr := range normalAttributes(attrs) {
		name, ok := accepts(attr.name)
		switch {
		case !ok:
			continue
		case attr.name == "style":
			attr.value = s.cleanStyle(attr.value)
			if attr.value == "" {
				continue
			}
		case name == "href":
			attr.value = safeAbsoluteURI(attr.value, "")
		}
		clean = append(clean, attribute{name, attr.value})
	}
	s.writeStart(tag, clean)
}

func (s *sanitizer) enter(tag string, attrs []attribute) []attribute {
	if dangerousElements[tag] {
		s.hidden++
	}
	if strings.HasSuffix(s.contentType, "html") {
		if declared, _ := attributeValue(attrs, "xmlns"); declared == "" {
			switch tag {
			case "svg":
				attrs = append(attrs, attribute{"xmlns", svgNamespace})
			case "math":
				attrs = append(attrs, attribute{"xmlns", mathNamespace})
			}
		}
	}
	if tag == "math" && hasAttribute(attrs, "xmlns", mathNamespace) {
		s.math++
	}
	if tag == "svg" && hasAttribute(attrs, "xmlns", svgNamespace) {
		s.svg++
	}
	return attrs
}

func declareXlink(attrs []attribute) []attribute {
	for _, attr := range attrs {
		if strings.HasPrefix(attr.name, "xlink:") {
			if !hasAttribute(attrs, "xmlns:xlink", xlinkNamespace) {
				attrs = append(attrs, attribute{"xmlns:xlink", xlinkNamespace})
			}
			break
		}
	}
	return attrs
}

func (s *sanitizer) endTag(tag string) {
	if !acceptableElements[tag] {
		if dangerousElements[tag] {
			s.hidden--
		}
		name, drawing := svgElementNames[tag]
		switch {
		case s.math != 0 && mathElements[tag]:
			if tag == "math" {
				s.math--
			}
		case s.svg != 0 && drawing:
			tag = name
			if tag == "svg" {
				s.svg--
			}
		default:
			return
		}
	}
	s.markupWriter.endTag(tag)
}

func (s *sanitizer) instruction(string) {}

func (s *sanitizer) declaration(string) {}

func (s *sanitizer) data(text string) {
	if s.hidden == 0 {
		s.markupWriter.data(text)
	}
}

func (s *sanitizer) parseComment(at int, report bool) int {
	if next := s.markupWriter.parseComment(at, report); next >= 0 {
		return next
	}
	from := min(at+4, len(s.raw))
	for {
		dashes := strings.Index(s.raw[from:], "--")
		if dashes < 0 {
			return len(s.raw)
		}
		from += dashes + 2
		if closing := strings.IndexByte(s.raw[from:], '>'); closing >= 0 {
			return from + closing + 1
		}
	}
}

func (s *sanitizer) cleanStyle(style string) string {
	style = styleURL.ReplaceAllString(style, " ")
	if !styleForm.MatchString(style) {
		return ""
	}
	if pytext.Strip(styleRule.ReplaceAllString(style, "")) != "" {
		return ""
	}
	var clean []string
	for _, match := range styleProperty.FindAllStringSubmatch(style, -1) {
		name, value := match[1], match[2]
		if value != "" && s.acceptsStyle(pytext.Lower(name), name, value) {
			clean = append(clean, name+": "+value+";")
		}
	}
	return strings.Join(clean, " ")
}

func (s *sanitizer) acceptsStyle(property, name, value string) bool {
	if acceptableProperties[property] {
		return true
	}
	group, _, _ := strings.Cut(name, "-")
	switch pytext.Lower(group) {
	case "background", "border", "margin", "padding":
		for _, keyword := range pytext.Fields(value) {
			if !acceptableKeywords[keyword] && !styleValue.MatchString(keyword) {
				return false
			}
		}
		return true
	}
	return s.svg != 0 && svgProperties[property]
}
