package mistune

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type blockState struct {
	src         string
	cursor      int
	tokens      []*Node
	parent      *blockState
	refs        map[string]string
	lazy        map[int]bool
	blanks      []int
	blanksKnown bool
}

func (s *blockState) child(src string) *blockState {
	return &blockState{src: src, parent: s, refs: s.refs}
}

func (s *blockState) depth() int {
	depth := 0
	for parent := s.parent; parent != nil; parent = parent.parent {
		depth++
	}
	return depth
}

func (s *blockState) line() string { return between(s.src, s.cursor, nextLine(s.src, s.cursor)) }

func (s *blockState) add(node *Node) { s.tokens = append(s.tokens, node) }

func (s *blockState) paragraph() *Node {
	if len(s.tokens) == 0 {
		return nil
	}
	if last := s.tokens[len(s.tokens)-1]; last.Kind == Paragraph {
		return last
	}
	return nil
}

func (s *blockState) addParagraph(text string) {
	if last := s.paragraph(); last != nil {
		last.source += text
		return
	}
	s.add(&Node{Kind: Paragraph, source: text, hasSource: true})
}

func (s *blockState) continueParagraph() (end int, ok bool) {
	last := s.paragraph()
	if last == nil {
		return 0, false
	}
	last.source += s.line()
	return nextLine(s.src, s.cursor), true
}

func (s *blockState) parse(containers bool) {
	rules := leafRules
	if containers {
		rules = containerRules
	}
	for s.cursor < len(s.src) {
		m, ok := search(s.src, s.cursor, rules)
		if !ok {
			s.addParagraph(s.src[s.cursor:])
			s.cursor = len(s.src)
			return
		}
		if m.start > s.cursor {
			s.addParagraph(s.src[s.cursor:m.start])
			s.cursor = m.start
		}
		if end, ok := s.apply(m); ok {
			s.cursor = end
			continue
		}
		line := s.line()
		s.addParagraph(line)
		s.cursor += len(line)
	}
}

func (s *blockState) apply(m match) (end int, ok bool) {
	switch m.rule {
	case blankLines:
		s.add(&Node{Kind: BlankLine})
		return m.end, true
	case thematicBreak:
		s.add(&Node{Kind: ThematicBreak})
		return m.end + 1, true
	case atxHeading:
		text := trimClosingHashes(strings.Trim(m.text, asciiWhitespace+"\v"))
		s.add(&Node{Kind: Heading, source: text, hasSource: true})
		return m.end + 1, true
	case indentCode:
		return s.indentCode()
	case fencedCode:
		return s.fencedCode(m)
	case setextHeading:
		return s.setextHeading(m)
	case blockQuote:
		return s.quote(), true
	case listMarker:
		return s.list(m), true
	case refLink:
		return s.refLink(m)
	case rawHTML, blockHTML:
		return s.html(m)
	}
	return 0, false
}

func trimClosingHashes(text string) string {
	trimmed := pytext.RStrip(text)
	bare := strings.TrimRight(trimmed, "#")
	if bare == trimmed {
		return text
	}
	if before := pytext.RStrip(bare); before != bare || bare == "" {
		return before
	}
	return text
}

func (s *blockState) indentCode() (end int, ok bool) {
	if end, ok := s.continueParagraph(); ok {
		return end, true
	}
	end = nextLine(s.src, s.cursor)
	for end < len(s.src) {
		next := nextLine(s.src, end)
		line := s.src[end:next]
		if !isIndentCode(strings.TrimSuffix(line, "\n")) && pytext.Strip(line) != "" {
			break
		}
		end = next
	}
	code := trimIndent(expandLeadingTab(s.src[s.cursor:end], 4), 4)
	s.add(&Node{Kind: BlockCode, Raw: strings.Trim(code, "\n")})
	return end, true
}

func (s *blockState) fencedCode(m match) (end int, ok bool) {
	if m.marker[0] == '`' && strings.Contains(m.text, "`") {
		return 0, false
	}
	start := m.end + 1
	code := tail(s.src, start)
	end = len(s.src)
	for pos := start; pos < len(s.src); pos = nextLine(s.src, pos) {
		line := s.src[pos:contentEnd(s.src, pos)]
		spaces := runLength(line, 0, ' ')
		size := runLength(line, spaces, m.marker[0])
		if spaces <= 3 && size >= len(m.marker) && strings.Trim(line[spaces+size:], " \t") == "" {
			code, end = s.src[start:pos], nextLine(s.src, pos)
			break
		}
	}
	code = trimIndent(code, len(m.spaces))
	s.add(&Node{Kind: BlockCode, Raw: code, Info: pytext.Strip(unescapeChars(m.text))})
	return end, true
}

func (s *blockState) setextHeading(m match) (end int, ok bool) {
	if s.lazy[s.cursor] {
		return 0, false
	}
	if last := s.paragraph(); last != nil {
		last.Kind = Heading
		return m.end + 1, true
	}
	if other, ok := matchAt(s.src, s.cursor, []rule{thematicBreak, listMarker}, plainIndent); ok {
		return s.apply(other)
	}
	return 0, false
}

func (s *blockState) refLink(m match) (end int, ok bool) {
	if end, ok := s.continueParagraph(); ok {
		return end, true
	}
	key := unikey(m.text)
	if key == "" {
		return 0, false
	}
	href, next := parseHref(s.src, m.end, true)
	if next < 0 {
		return 0, false
	}
	end = -1
	if title := titleEnd(s.src, next, s.blankAfter(next)); title >= 0 {
		end = blankToLine(s.src, title)
	}
	if end < 0 {
		end = blankToLine(s.src, next)
	}
	if end < 0 {
		return 0, false
	}
	if _, known := s.refs[key]; !known {
		s.refs[key] = escapeURL(unescapeChars(href))
	}
	return end, true
}

func blankToLine(s string, pos int) int {
	pos = skipBlanks(s, pos)
	if pos < len(s) && s[pos] == '\n' {
		return pos + 1
	}
	return -1
}

func (s *blockState) blankAfter(pos int) int {
	if !s.blanksKnown {
		s.blanksKnown = true
		for at := 0; at < len(s.src); {
			if end := blankRun(s.src, at); end > at {
				s.blanks = append(s.blanks, at)
				at = end
				continue
			}
			at = nextLine(s.src, at)
		}
	}
	if i, _ := slices.BinarySearch(s.blanks, pos); i < len(s.blanks) {
		return s.blanks[i]
	}
	return len(s.src)
}

func quoteLine(line string) (text string, ok bool) {
	spaces := runLength(line, 0, ' ')
	if spaces > 3 || spaces >= len(line) || line[spaces] != '>' {
		return "", false
	}
	return trimIndent(expandLeadingTab(line[spaces+1:], 3), 1), true
}

func (s *blockState) quote() int {
	text, end, broken, lazy := s.quoteText()
	child := s.child(text)
	child.lazy = lazy
	child.parse(s.depth() < maxNested-1)
	node := &Node{Kind: BlockQuote, Children: child.tokens}
	if broken {
		s.tokens = slices.Insert(s.tokens, max(len(s.tokens)-1, 0), node)
		return end
	}
	s.add(node)
	return s.cursor
}

func (s *blockState) quoteText() (text string, end int, broken bool, lazy map[int]bool) {
	line := s.line()
	first, _ := quoteLine(line)
	s.cursor += len(line)
	var b strings.Builder
	b.WriteString(first)
	_, strict := matchAt(first, 0, []rule{blankLines, indentCode, fencedCode}, plainIndent)
	lazy = map[int]bool{}
	afterBlank := false
	for s.cursor < len(s.src) {
		line := s.line()
		if quoted, ok := quoteLine(line); ok {
			b.WriteString(quoted)
			s.cursor += len(line)
			afterBlank = pytext.Strip(quoted) == ""
			continue
		}
		if strict || afterBlank {
			break
		}
		if m, ok := matchAt(s.src, s.cursor, quoteBreakRules, plainIndent); ok {
			if end, broken = s.apply(m); broken {
				break
			}
		}
		lazy[b.Len()] = true
		b.WriteString(expandLeadingTab(line, 3))
		s.cursor += len(line)
	}
	return expandTab(b.String()), end, broken, lazy
}

func (s *blockState) html(m match) (end int, ok bool) {
	switch {
	case m.marker == "<!--":
		return s.htmlUntil("-->", m.end), true
	case m.marker == "<?":
		return s.htmlUntil("?>", m.end), true
	case m.marker == "<![CDATA[":
		return s.htmlUntil("]]>", m.end), true
	case strings.HasPrefix(m.marker, "<!"):
		return s.htmlUntil(">", m.end), true
	}
	name, closing := strings.CutPrefix(strings.ToLower(m.marker[1:]), "/")
	if !closing && slices.Contains(preTags, name) {
		return s.htmlUntil("</"+name+">", m.end), true
	}
	if slices.Contains(blockTags, name) {
		return s.htmlUntilBlank(), true
	}
	if end, ok := s.continueParagraph(); ok {
		return end, true
	}
	pattern := openTagEnd
	if closing {
		pattern = closeTagEnd
	}
	if pattern.MatchString(between(s.src, m.end, nextLine(s.src, s.cursor))) {
		return s.htmlUntilBlank(), true
	}
	return 0, false
}

func (s *blockState) htmlUntil(marker string, start int) int {
	end := len(s.src)
	if at := strings.Index(tail(s.src, start), marker); at >= 0 {
		end = nextLine(s.src, start+at)
	}
	s.add(&Node{Kind: BlockHTML, Raw: s.src[s.cursor:end]})
	return end
}

func (s *blockState) htmlUntilBlank() int {
	end := len(s.src)
	for pos := s.cursor; pos < len(s.src); pos = nextLine(s.src, pos) {
		if blankRun(s.src, pos) > pos {
			end = pos
			break
		}
	}
	s.add(&Node{Kind: BlockHTML, Raw: s.src[s.cursor:end]})
	return end
}
