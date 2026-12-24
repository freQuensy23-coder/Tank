package webpage

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/encoding/unicode"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

var (
	openedTag     = regexp.MustCompile(`^<[A-Za-z]`)
	foreignEndTag = regexp.MustCompile(`</[A-Za-z]+[\t\n\f\r />]`)
)

func Text(body []byte) string {
	source := decodeUTF8(body)
	root, err := html.ParseWithOptions(strings.NewReader(repair(source)), html.ParseOptionEnableScripting(false))
	if err != nil {
		return flatText(source)
	}
	var parts []string
	collect(pageBody(root), &parts)
	return strings.Join(parts, " ")
}

func decodeUTF8(body []byte) string {
	if utf8.Valid(body) {
		return string(body)
	}
	decoded, err := unicode.UTF8.NewDecoder().Bytes(body)
	if err != nil {
		return strings.ToValidUTF8(string(body), string(utf8.RuneError))
	}
	return string(decoded)
}

func isHidden(name string) bool {
	return name == "script" || name == "style" || name == "noscript"
}

func pageBody(root *html.Node) *html.Node {
	for page := root.FirstChild; page != nil; page = page.NextSibling {
		if page.Type != html.ElementNode {
			continue
		}
		for part := page.FirstChild; part != nil; part = part.NextSibling {
			if part.Type == html.ElementNode && part.DataAtom == atom.Body {
				return part
			}
		}
	}
	return nil
}

func collect(node *html.Node, parts *[]string) {
	if node == nil {
		return
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch {
		case child.Type == html.TextNode:
			*parts = append(*parts, pytext.Strip(textOf(child)))
		case child.Type != html.ElementNode || !isHidden(child.Data):
			collect(child, parts)
		}
	}
}

func textOf(node *html.Node) string {
	switch node.Parent.DataAtom {
	case atom.Xmp, atom.Iframe, atom.Noembed, atom.Noframes, atom.Plaintext:
		if node.Parent.Namespace == "" && foreignEndTag.MatchString(node.Data) {
			return html.UnescapeString(node.Data)
		}
	}
	return node.Data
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

func flatText(source string) string {
	var parts []string
	hidden := map[string]int{}
	tokens := html.NewTokenizer(strings.NewReader(source))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return strings.Join(parts, " ")
		case html.TextToken:
			if len(hidden) == 0 {
				parts = append(parts, pytext.Strip(string(tokens.Text())))
			}
		case html.StartTagToken:
			if name, _ := tokens.TagName(); isHidden(string(name)) {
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
