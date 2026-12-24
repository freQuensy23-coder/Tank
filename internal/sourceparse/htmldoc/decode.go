package htmldoc

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
)

var openedTag = regexp.MustCompile(`^<[A-Za-z]`)

var charsetName = regexp.MustCompile(`(?i)charset[\s]*=[\s"']*([^\s"';/>]+)`)

func decodePage(payload []byte) string {
	for mark, order := range map[string]unicode.Endianness{
		"\xff\xfe": unicode.LittleEndian, "\xfe\xff": unicode.BigEndian,
	} {
		if bytes.HasPrefix(payload, []byte(mark)) {
			return decodeAs(unicode.UTF16(order, unicode.IgnoreBOM), payload)
		}
	}
	if name := declaredCharset(payload); name != "" {
		set, err := htmlindex.Get(name)
		if err == nil && !strings.HasPrefix(strings.ToLower(name), "utf") {
			return decodeAs(set, payload)
		}
	}
	return dropInvalid(string(payload))
}

func decodeAs(set encoding.Encoding, payload []byte) string {
	decoded, err := set.NewDecoder().Bytes(payload)
	if err != nil {
		return dropInvalid(string(payload))
	}
	return strings.ReplaceAll(string(decoded), "\ufffd", "")
}

func declaredCharset(payload []byte) string {
	if !charsetName.Match(payload) {
		return ""
	}
	tokens := html.NewTokenizer(bytes.NewReader(payload))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := string(tokens.Raw())
			if name, _ := tokens.TagName(); string(name) != "meta" {
				continue
			}
			if match := charsetName.FindStringSubmatch(raw); match != nil {
				return match[1]
			}
		}
	}
}

func dropInvalid(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	return strings.ToValidUTF8(text, "")
}

func repair(source string) string {
	open := strings.LastIndexByte(source, '<')
	if open < 0 || strings.ContainsAny(source[open:], ">/ \t\n\f\r") {
		return source
	}
	tokens := html.NewTokenizer(strings.NewReader(source))
	end, start, count := 0, 0, 0
	for tokens.Next() != html.ErrorToken {
		start = end
		end += len(tokens.Raw())
		count++
	}
	switch {
	case end == len(source) && open == end-1 && count > 1:
		return source[:start]
	case end == open && openedTag.MatchString(source[open:]):
		return source[:open] + source[open+1:]
	}
	return source
}

func flatten(source string) *html.Node {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	page := &html.Node{Type: html.ElementNode, Data: "html", DataAtom: atom.Html}
	root := &html.Node{Type: html.DocumentNode}
	root.AppendChild(page)
	page.AppendChild(body)
	hidden := map[string]int{}
	tokens := html.NewTokenizer(strings.NewReader(source))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return root
		case html.TextToken:
			if len(hidden) == 0 {
				body.AppendChild(&html.Node{Type: html.TextNode, Data: string(tokens.Text())})
			}
		case html.StartTagToken:
			if name, _ := tokens.TagName(); isRemoved(string(name)) {
				hidden[string(name)]++
			}
		case html.EndTagToken:
			name, _ := tokens.TagName()
			if hidden[string(name)]--; hidden[string(name)] <= 0 {
				delete(hidden, string(name))
			}
		}
	}
}

func isRemoved(name string) bool {
	return strings.Contains(","+removedElements+",", ","+name+",")
}
