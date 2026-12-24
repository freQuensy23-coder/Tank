package mistune

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const triggers = "\\`*_![]<\n"

var (
	autoLink  = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]{1,31}:[^<>\x00-\x20]*>$`)
	autoEmail = regexp.MustCompile("^<[a-zA-Z0-9.!#$%&'*+\\/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?" +
		`(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*>$`)
	inlineTag   = regexp.MustCompile(`^(?:<` + tagName + attributes + space + `*/?>|</` + tagName + space + `*>)`)
	declaration = regexp.MustCompile(`^<![A-Z]+[ \t\n\r\f]`)
)

type bracket struct {
	start    int
	index    int
	image    bool
	previous *bracket
	inactive bool
	nested   bool
	depth    int
}

type inlineState struct {
	src       string
	refs      map[string]string
	tokens    []*Node
	inLink    bool
	brackets  []*bracket
	lastLink  *bracket
	codeKnown bool
	code      map[int][]int
}

func parseInline(src string, refs map[string]string) []*Node {
	s := &inlineState{src: src, refs: refs}
	if src == "" {
		s.addText("")
	}
	for pos := 0; pos < len(src); {
		start := nextTrigger(src, pos)
		if start > pos {
			s.addText(src[pos:start])
		}
		if start >= len(src) {
			break
		}
		end, ok := s.apply(start)
		if !ok {
			end = start + 1
			s.addText(src[start:end])
		}
		pos = end
	}
	return finalize(s.tokens, maxNested)
}

func nextTrigger(src string, pos int) int {
	at := strings.IndexAny(src[pos:], triggers)
	if at < 0 {
		return len(src)
	}
	at += pos
	if src[at] != '\n' {
		return at
	}
	start := at
	for start > pos && src[start-1] == ' ' {
		start--
	}
	return start
}

func (s *inlineState) add(node *Node) {
	s.tokens = append(s.tokens, node)
	if len(s.brackets) == 0 || !node.nests() {
		return
	}
	if top := s.brackets[len(s.brackets)-1]; node.autolink == "" || top.image {
		top.depth = max(top.depth, depthOf([]*Node{node}))
	}
}

func (s *inlineState) addText(text string) { s.add(&Node{Kind: Text, Raw: text}) }

func (s *inlineState) apply(pos int) (end int, ok bool) {
	switch s.src[pos] {
	case '\\':
		return s.escape(pos)
	case '`':
		return s.codeSpan(pos), true
	case '*', '_':
		end = pos
		for end < len(s.src) && (s.src[end] == '*' || s.src[end] == '_') {
			end++
		}
		s.addText(s.src[pos:end])
		return end, true
	case '!', '[':
		return s.openBracket(pos)
	case ']':
		return s.closeBrackets(pos), true
	case '<':
		return s.angle(pos)
	}
	return s.lineBreak(pos)
}

func (s *inlineState) escape(pos int) (end int, ok bool) {
	end = pos
	for end < len(s.src) && escapedAt(s.src, end) {
		end += 2
	}
	if end > pos {
		s.add(&Node{Kind: Text, Raw: unescapeChars(s.src[pos:end]), literal: true})
		return end, true
	}
	if !strings.HasPrefix(s.src[pos:], "\\\n") {
		return 0, false
	}
	s.add(&Node{Kind: LineBreak})
	return skipSpace(s.src, pos+2), true
}

func (s *inlineState) lineBreak(pos int) (end int, ok bool) {
	spaces := runLength(s.src, pos, ' ')
	kind := SoftBreak
	if spaces >= 2 {
		kind = LineBreak
	}
	s.add(&Node{Kind: kind})
	return skipSpace(s.src, pos+spaces+1), true
}

func (s *inlineState) codeSpan(pos int) int {
	size := runLength(s.src, pos, '`')
	start := pos + size
	end, ok := s.codeEnd(size, start)
	if !ok {
		s.addText(s.src[pos:start])
		return start
	}
	code := strings.ReplaceAll(s.src[start:end], "\n", " ")
	if strings.Trim(code, " ") != "" && code[0] == ' ' && code[len(code)-1] == ' ' {
		code = code[1 : len(code)-1]
	}
	s.add(&Node{Kind: CodeSpan, Raw: code})
	return end + size
}

func (s *inlineState) codeEnd(size, start int) (end int, ok bool) {
	if !s.codeKnown {
		s.codeKnown = true
		s.code = map[int][]int{}
		for pos := 0; pos < len(s.src); pos++ {
			if run := runLength(s.src, pos, '`'); run > 0 {
				s.code[run] = append(s.code[run], pos)
				pos += run
			}
		}
	}
	runs := s.code[size]
	for len(runs) > 0 && runs[0] < start {
		runs = runs[1:]
	}
	s.code[size] = runs
	if len(runs) == 0 {
		return 0, false
	}
	return runs[0], true
}

func (s *inlineState) angle(pos int) (end int, ok bool) {
	rest := s.src[pos:]
	if closing := strings.IndexByte(rest, '>'); closing >= 0 {
		text := rest[:closing+1]
		target := text[1:closing]
		switch {
		case autoLink.MatchString(text):
		case autoEmail.MatchString(text):
			target = "mailto:" + target
		default:
			return s.inlineHTML(pos)
		}
		if s.inLink {
			s.addText(text)
		} else {
			label := &Node{Kind: Text, Raw: text[1:closing]}
			s.add(&Node{Kind: Link, URL: escapeURL(target), Children: []*Node{label}, autolink: text})
		}
		return pos + closing + 1, true
	}
	return 0, false
}

func (s *inlineState) inlineHTML(pos int) (end int, ok bool) {
	rest := s.src[pos:]
	size := inlineHTMLSize(rest)
	if size == 0 {
		return 0, false
	}
	html := rest[:size]
	s.add(&Node{Kind: InlineHTML, Raw: html})
	switch opening := strings.ToLower(html[:min(len(html), 4)]); {
	case strings.HasPrefix(opening, "<a "), strings.HasPrefix(opening, "<a>"):
		s.inLink = true
	case opening == "</a ", opening == "</a>":
		s.inLink = false
	}
	return pos + size, true
}

func inlineHTMLSize(rest string) int {
	for _, short := range []string{"<!-->", "<!--->"} {
		if strings.HasPrefix(rest, short) {
			return len(short)
		}
	}
	opening, marker := "", ""
	switch {
	case strings.HasPrefix(rest, "<!--"):
		opening, marker = "<!--", "-->"
	case strings.HasPrefix(rest, "<?"):
		opening, marker = "<?", "?>"
	case strings.HasPrefix(rest, "<![CDATA["):
		opening, marker = "<![CDATA[", "]]>"
	case strings.HasPrefix(rest, "<!"):
		opening, marker = declaration.FindString(rest), ">"
	default:
		return len(inlineTag.FindString(rest))
	}
	if opening == "" {
		return 0
	}
	at := strings.Index(rest[len(opening):], marker)
	if at < 0 {
		return 0
	}
	return len(opening) + at + len(marker)
}

func (s *inlineState) openBracket(pos int) (end int, ok bool) {
	end = pos + 1
	image := s.src[pos] == '!'
	if image {
		if end >= len(s.src) || s.src[end] != '[' {
			return 0, false
		}
		end++
	}
	if len(s.brackets) > 0 {
		s.brackets[len(s.brackets)-1].nested = true
	}
	opened := &bracket{start: end, index: len(s.tokens), image: image, previous: s.lastLink}
	if !image {
		s.lastLink = opened
	}
	s.addText(s.src[pos:end])
	s.brackets = append(s.brackets, opened)
	return end, true
}

func (s *inlineState) closeBrackets(pos int) int {
	end := pos + runLength(s.src, pos, ']')
	if len(s.refs) == 0 {
		literal := end
		if strings.HasPrefix(s.src[end:], "(") {
			literal--
		}
		if literal > pos {
			s.discard(literal - pos)
			s.addText(s.src[pos:literal])
			pos = literal
		}
	}
	for pos < end {
		if len(s.brackets) == 0 {
			s.addText(s.src[pos:end])
			return end
		}
		pos = s.closeBracket(pos)
	}
	return pos
}

func (s *inlineState) discard(count int) {
	if count >= len(s.brackets) {
		s.brackets, s.lastLink = nil, nil
		return
	}
	kept := len(s.brackets) - count
	discarded := s.brackets[kept:]
	s.brackets = s.brackets[:kept]
	parent := s.brackets[kept-1]
	found := false
	for _, gone := range discarded {
		parent.depth = max(parent.depth, gone.depth)
		if !gone.image && !found {
			s.lastLink = gone.previous
			found = true
		}
	}
}

func (s *inlineState) closeBracket(pos int) int {
	opener := s.brackets[len(s.brackets)-1]
	s.brackets = s.brackets[:len(s.brackets)-1]
	if !opener.image {
		s.lastLink = opener.previous
	}
	if len(s.brackets) > 0 {
		parent := s.brackets[len(s.brackets)-1]
		parent.depth = max(parent.depth, opener.depth)
	}
	url, end := "", -1
	if !opener.inactive && (opener.image || !s.inLink) && opener.depth < maxNested {
		url, end = s.target(opener, pos)
	}
	if end < 0 {
		s.addText("]")
		return pos + 1
	}
	children := append([]*Node(nil), s.tokens[opener.index+1:]...)
	if !opener.image {
		for i, child := range children {
			if child.autolink != "" {
				children[i] = &Node{Kind: Text, Raw: child.autolink, literal: true}
			}
		}
	}
	node := &Node{Kind: Link, URL: url, Children: finalize(children, maxNested-1)}
	if opener.image {
		node.Kind = Image
	}
	s.tokens = s.tokens[:opener.index]
	s.add(node)
	if !opener.image {
		for earlier := s.lastLink; earlier != nil && !earlier.inactive; earlier = earlier.previous {
			earlier.inactive = true
		}
	}
	return end
}

func (s *inlineState) target(opener *bracket, closing int) (url string, end int) {
	after := closing + 1
	if strings.HasPrefix(s.src[after:], "(") {
		if url, end := parseDestination(s.src, after+1); end >= 0 {
			return url, end
		}
	}
	if len(s.refs) == 0 {
		return "", -1
	}
	label, next := "", -1
	if strings.HasPrefix(s.src[after:], "[") {
		label, next = parseLabel(s.src, after+1)
	}
	if label == "" {
		text := s.src[opener.start:closing]
		if opener.nested || utf8.RuneCountInString(text) > maxLabel {
			return "", -1
		}
		label = text
	}
	url, known := s.refs[unikey(label)]
	if !known {
		return "", -1
	}
	if next < 0 {
		next = after
	}
	return url, next
}
