package htmldoc

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type Document struct {
	root   *html.Node
	quirks bool
}

type Node struct {
	node *html.Node
	doc  *Document
}

var foreignEndTag = regexp.MustCompile(`</[A-Za-z]+[\t\n\f\r />]`)

const removedElements = "script,style,nav,footer,header,noscript"

func Parse(payload []byte) *Document {
	return parse(decodePage(payload))
}

func ParseString(text string) *Document {
	return parse(text)
}

func Text(source string) string {
	doc := ParseString(source)
	for _, node := range doc.CSS(removedElements) {
		if node.node.Parent != nil {
			node.node.Parent.RemoveChild(node.node)
		}
	}
	return pytext.CollapseSpace(doc.Text(" "))
}

func parse(source string) *Document {
	root, err := html.ParseWithOptions(strings.NewReader(repair(source)), html.ParseOptionEnableScripting(false))
	if err != nil {
		root = flatten(source)
	}
	decodeRawText(root)
	return &Document{root: root, quirks: isQuirky(root)}
}

func decodeRawText(node *html.Node) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode && isRawText(node) && node.DataAtom != atom.Script &&
			foreignEndTag.MatchString(child.Data) {
			child.Data = html.UnescapeString(child.Data)
		}
		decodeRawText(child)
	}
}

func isQuirky(root *html.Node) bool {
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.DoctypeNode {
			return child.Data != "html"
		}
	}
	return true
}

func (d *Document) element(name atom.Atom) *html.Node {
	for child := d.root.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode {
			continue
		}
		for part := child.FirstChild; part != nil; part = part.NextSibling {
			if part.Type == html.ElementNode && part.DataAtom == name {
				return part
			}
		}
	}
	return nil
}

func (d *Document) Body() *Node {
	if body := d.element(atom.Body); body != nil {
		return &Node{node: body, doc: d}
	}
	return nil
}

func (d *Document) Text(separator string) string {
	body := d.Body()
	if body == nil {
		return ""
	}
	return body.Text(separator, false)
}

func (d *Document) CSS(selector string) []*Node {
	return d.find(d.root, selector)
}

func (d *Document) First(selector string) *Node {
	if found := d.CSS(selector); len(found) > 0 {
		return found[0]
	}
	return nil
}

func (n *Node) CSS(selector string) []*Node {
	return n.doc.find(n.node, selector)
}

func (n *Node) Text(separator string, strip bool) string {
	var parts []string
	var walk func(node *html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			text := node.Data
			if strip {
				text = pytext.Strip(text)
			}
			parts = append(parts, text)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(n.node)
	return strings.Join(parts, separator)
}

func (n *Node) HTML() string {
	var out bytes.Buffer
	render(&out, n.node)
	return out.String()
}

func (n *Node) Attribute(name string) (value string, ok bool) {
	for i := len(n.node.Attr) - 1; i >= 0; i-- {
		if attributeName(n.node.Attr[i]) == name {
			value = n.node.Attr[i].Val
			return value, value != ""
		}
	}
	return "", false
}

func attributeName(attribute html.Attribute) string {
	if attribute.Namespace != "" {
		return attribute.Namespace + ":" + attribute.Key
	}
	return attribute.Key
}
