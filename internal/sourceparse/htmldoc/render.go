package htmldoc

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	textEscaper      = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;")
	attributeEscaper = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "\u00a0", "&nbsp;")
)

func render(out *bytes.Buffer, node *html.Node) {
	switch node.Type {
	case html.TextNode:
		if node.Parent != nil && isRawText(node.Parent) {
			out.WriteString(node.Data)
			return
		}
		out.WriteString(textEscaper.Replace(node.Data))
		return
	case html.CommentNode:
		out.WriteString("<!--" + node.Data + "-->")
		return
	case html.DoctypeNode:
		out.WriteString("<!DOCTYPE " + node.Data + ">")
		return
	case html.ElementNode:
		out.WriteString("<" + node.Data)
		for _, attribute := range node.Attr {
			out.WriteString(" " + attributeName(attribute) + `="` + attributeEscaper.Replace(attribute.Val) + `"`)
		}
		out.WriteString(">")
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		render(out, child)
	}
	if node.Type == html.ElementNode && !isVoid(node) {
		out.WriteString("</" + node.Data + ">")
	}
}

func isRawText(node *html.Node) bool {
	if node.Namespace != "" {
		return false
	}
	switch node.DataAtom {
	case atom.Style, atom.Script, atom.Xmp, atom.Iframe, atom.Noembed, atom.Noframes, atom.Plaintext:
		return true
	}
	return false
}

func isVoid(node *html.Node) bool {
	if node.Namespace != "" {
		return false
	}
	switch node.DataAtom {
	case atom.Area, atom.Base, atom.Br, atom.Col, atom.Embed, atom.Hr, atom.Img, atom.Input, atom.Keygen,
		atom.Link, atom.Meta, atom.Param, atom.Source, atom.Track, atom.Wbr:
		return true
	}
	return node.Data == "bgsound" || node.Data == "frame"
}
