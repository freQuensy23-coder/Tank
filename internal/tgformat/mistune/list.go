package mistune

import (
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type listItem struct {
	source  string
	next    match
	hasNext bool
	loose   bool
	end     int
	broken  bool
	index   int
}

func (s *blockState) list(m match) int {
	if pytext.Strip(m.text) == "" || !startsAtOne(m.marker) {
		if end, ok := s.continueParagraph(); ok {
			return end
		}
	}
	list := &Node{Kind: List}
	s.cursor = m.end + 1
	containers := s.depth() < maxNested-1
	item := listItem{next: m, hasNext: true}
	for item.hasNext {
		item = s.listItem(list, item.next, containers)
	}
	tighten(list)
	if item.broken {
		s.tokens = slices.Insert(s.tokens, item.index, list)
		return item.end
	}
	s.add(list)
	return s.cursor
}

func startsAtOne(marker string) bool {
	if len(marker) == 1 {
		return true
	}
	start, err := strconv.Atoi(pyrepr.ASCIIDigits(marker[:len(marker)-1]))
	return err == nil && start == 1
}

func tighten(list *Node) {
	if list.loose {
		return
	}
	for _, item := range list.Children {
		for _, child := range item.Children {
			switch child.Kind {
			case Paragraph:
				child.Kind = BlockText
			case List:
				tighten(child)
			}
		}
	}
}

func isLoose(nodes []*Node) bool {
	paragraphs := 0
	for _, node := range nodes {
		switch node.Kind {
		case BlankLine:
			return true
		case Paragraph:
			paragraphs++
		}
	}
	return paragraphs > 1
}

func (s *blockState) listItem(list *Node, m match, containers bool) listItem {
	leading := len(m.spaces) + pytext.Len(m.marker)
	text, width := itemText(m.text, leading)
	item := s.itemLines(m.marker, leading, text, width)
	child := s.child(stripEnd(text + dedent(item.source, width)))
	child.parse(containers)
	if item.loose || isLoose(child.tokens) {
		list.loose = true
	}
	list.Children = append(list.Children, &Node{Kind: ListItem, Children: child.tokens})
	return item
}

func itemText(text string, leading int) (expanded string, width int) {
	text = expandLeadingTabs(text, leading)
	if pytext.Strip(text) == "" {
		return "", leading + 1
	}
	indent := runLength(text, 0, ' ')
	if indent >= 5 {
		indent = 1
	}
	return text[indent:] + "\n", leading + indent
}

func (s *blockState) itemLines(marker string, leading int, text string, width int) listItem {
	item := listItem{}
	var source strings.Builder
	afterBlank := false
	for s.cursor < len(s.src) {
		raw := s.line()
		next := s.cursor + len(raw)
		if blankRun(raw, 0) > 0 {
			source.WriteString("\n")
			afterBlank = true
			s.cursor = next
			continue
		}
		if indented(raw, width) {
			if afterBlank && text == "" && pytext.Strip(source.String()) == "" {
				break
			}
			source.WriteString(raw)
			afterBlank = false
			s.cursor = next
			continue
		}
		breaking, breaks := match{}, false
		if s.cursor > 0 {
			breaking, breaks = matchAt(s.src, s.cursor, listBreakRules, min(leading, plainIndent))
		}
		if !breaks || breaking.rule != thematicBreak {
			if sibling, ok := matchSibling(raw, marker, min(leading, plainIndent)); ok {
				item.next, item.hasNext, item.loose = sibling, true, afterBlank
				s.cursor = next
				break
			}
		}
		if breaks {
			if breaking.rule == listMarker {
				break
			}
			item.index = len(s.tokens)
			if item.end, item.broken = s.apply(breaking); item.broken {
				break
			}
		}
		if afterBlank {
			break
		}
		source.WriteString(raw)
		s.cursor = next
	}
	item.source = source.String()
	return item
}

func matchSibling(raw, marker string, indent int) (match, bool) {
	line := strings.TrimSuffix(expandLeadingTabs(raw, 0), "\n")
	m, ok := matchAt(line, 0, []rule{listMarker}, indent)
	if !ok || m.marker[len(m.marker)-1] != marker[len(marker)-1] {
		return match{}, false
	}
	return m, true
}

func dedent(source string, width int) string {
	lines := strings.Split(source, "\n")
	for i, line := range lines {
		if indented(line, width) {
			lines[i] = stripIndent(line, width)
		} else {
			lines[i] = expandLeadingTabs(line, 0)
		}
	}
	return strings.Join(lines, "\n")
}

func indented(line string, columns int) bool {
	width := 0
	for i := 0; i < len(line) && isBlank(line[i]); i++ {
		width = nextColumn(line[i], width)
		if width >= columns {
			return true
		}
	}
	return false
}

func nextColumn(c byte, column int) int {
	if c == '\t' {
		return column + 4 - column%4
	}
	return column + 1
}

func stripIndent(line string, columns int) string {
	width, index := 0, 0
	for index < len(line) && width < columns && isBlank(line[index]) {
		width = nextColumn(line[index], width)
		index++
	}
	return strings.Repeat(" ", width-columns) + expandLeadingTabs(line[index:], width)
}

func expandLeadingTabs(line string, column int) string {
	var b strings.Builder
	index := 0
	for ; index < len(line) && isBlank(line[index]); index++ {
		next := nextColumn(line[index], column)
		b.WriteString(strings.Repeat(" ", next-column))
		column = next
	}
	return b.String() + line[index:]
}
