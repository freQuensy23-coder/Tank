package mistune

import "strings"

type Kind int

const (
	Paragraph Kind = iota
	BlockText
	Heading
	BlockCode
	BlockQuote
	BlockHTML
	List
	ListItem
	ThematicBreak
	BlankLine
	Text
	CodeSpan
	Emphasis
	Strong
	Link
	Image
	LineBreak
	SoftBreak
	InlineHTML
)

const maxNested = 20

type Node struct {
	Kind     Kind
	Raw      string
	Info     string
	URL      string
	Children []*Node

	source    string
	hasSource bool
	loose     bool
	literal   bool
	autolink  string
}

func Parse(markdown string) []*Node {
	source := strings.ReplaceAll(markdown, "\r\n", "\n")
	source = strings.ReplaceAll(source, "\r", "\n")
	if !strings.HasSuffix(source, "\n") {
		source += "\n"
	}
	state := &blockState{src: source, refs: map[string]string{}}
	state.parse(true)
	resolveInline(state.tokens, state.refs)
	return state.tokens
}

func resolveInline(nodes []*Node, refs map[string]string) {
	for _, node := range nodes {
		if node.hasSource {
			node.Children = parseInline(strings.Trim(node.source, " \r\n\t\f"), refs)
			continue
		}
		resolveInline(node.Children, refs)
	}
}

func depthOf(nodes []*Node) int {
	deepest := 0
	for _, node := range nodes {
		if node.nests() {
			deepest = max(deepest, 1+depthOf(node.Children))
		}
	}
	return deepest
}

func (n *Node) nests() bool {
	return n.Kind == Link || n.Kind == Image || n.Kind == Emphasis || n.Kind == Strong
}
