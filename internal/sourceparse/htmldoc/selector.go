package htmldoc

import (
	"strings"

	"golang.org/x/net/html"
)

type compound struct {
	tag        string
	id         string
	classes    []string
	attributes []attributeTest
}

type attributeTest struct {
	name, value string
	hasValue    bool
}

func (d *Document) find(scope *html.Node, selector string) []*Node {
	var found []*Node
	for _, alternative := range splitOutside(selector, ',') {
		chain := parseChain(alternative)
		var walk func(node *html.Node)
		walk = func(node *html.Node) {
			if d.matches(scope, node, chain) {
				found = append(found, &Node{node: node, doc: d})
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				walk(child)
			}
		}
		walk(scope)
	}
	return found
}

func (d *Document) matches(scope, node *html.Node, chain []compound) bool {
	last := len(chain) - 1
	if !d.matchesOne(node, chain[last]) {
		return false
	}
	next := last - 1
	for ancestor := node; next >= 0; {
		if ancestor == scope {
			return false
		}
		ancestor = ancestor.Parent
		if ancestor == nil {
			return false
		}
		if d.matchesOne(ancestor, chain[next]) {
			next--
		}
	}
	return true
}

func (d *Document) matchesOne(node *html.Node, c compound) bool {
	if node.Type != html.ElementNode || c.tag != "" && !strings.EqualFold(node.Data, c.tag) {
		return false
	}
	if c.id != "" && !d.sameName(rawAttribute(node, "id"), c.id) {
		return false
	}
	for _, class := range c.classes {
		if !d.hasClass(node, class) {
			return false
		}
	}
	for _, test := range c.attributes {
		if !hasAttribute(node, test) {
			return false
		}
	}
	return true
}

func (d *Document) hasClass(node *html.Node, class string) bool {
	for _, name := range strings.FieldsFunc(rawAttribute(node, "class"), isHTMLSpace) {
		if d.sameName(name, class) {
			return true
		}
	}
	return false
}

func (d *Document) sameName(a, b string) bool {
	return a == b || d.quirks && strings.EqualFold(a, b)
}

func rawAttribute(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attributeName(attribute) == name {
			return attribute.Val
		}
	}
	return ""
}

func hasAttribute(node *html.Node, test attributeTest) bool {
	for _, attribute := range node.Attr {
		if strings.EqualFold(attributeName(attribute), test.name) &&
			(!test.hasValue || strings.EqualFold(attribute.Val, test.value)) {
			return true
		}
	}
	return false
}

func isHTMLSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

func splitOutside(selector string, separator byte) []string {
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(selector); i++ {
		switch {
		case selector[i] == '"':
			quoted = !quoted
		case selector[i] == separator && !quoted:
			parts = append(parts, selector[start:i])
			start = i + 1
		}
	}
	return append(parts, selector[start:])
}

func parseChain(selector string) []compound {
	var chain []compound
	for _, part := range splitOutside(strings.TrimSpace(selector), ' ') {
		if part != "" {
			chain = append(chain, parseCompound(part))
		}
	}
	return chain
}

func parseCompound(text string) compound {
	var c compound
	end := nameEnd(text)
	c.tag, text = text[:end], text[end:]
	for text != "" {
		if text[0] == '[' {
			closing := strings.IndexByte(text, ']')
			name, value, hasValue := strings.Cut(text[1:closing], "=")
			c.attributes = append(c.attributes,
				attributeTest{name: name, value: strings.Trim(value, `"`), hasValue: hasValue})
			text = text[closing+1:]
			continue
		}
		end = 1 + nameEnd(text[1:])
		if text[0] == '#' {
			c.id = text[1:end]
		} else {
			c.classes = append(c.classes, text[1:end])
		}
		text = text[end:]
	}
	return c
}

func nameEnd(text string) int {
	if end := strings.IndexAny(text, "#.["); end >= 0 {
		return end
	}
	return len(text)
}
