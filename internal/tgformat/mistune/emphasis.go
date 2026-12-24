package mistune

import (
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

var referenceTail = regexp.MustCompile(`^(?:#[0-9]{1,7};|#[xX][0-9a-fA-F]+;|[^\t\n\f <&#;]{1,32};)`)

type delimiter struct {
	index    int
	marker   byte
	length   int
	original int
	opens    bool
	closes   bool
}

type openerKey struct {
	marker    byte
	remainder int
	opens     bool
}

type emphasis struct {
	parts      []*Node
	delimiters []*delimiter
}

func finalize(tokens []*Node, remaining int) []*Node {
	if len(tokens) > 1 {
		tokens = coalesce(tokens)
	}
	if !slices.ContainsFunc(tokens, func(n *Node) bool {
		return n.Kind == Text && !n.literal && strings.ContainsAny(n.Raw, "*_")
	}) {
		return tokens
	}
	source := emphasisSource(tokens)
	e := &emphasis{}
	pos := 0
	for _, token := range tokens {
		if token.Kind == Text && !token.literal {
			e.split(token.Raw, source, pos)
		} else {
			e.parts = append(e.parts, token)
		}
		pos += len(sourceOf(token))
	}
	if !e.pairDense() {
		e.pair(remaining)
	}
	return mergeText(e.parts)
}

func splitsReference(left, right string) bool {
	return strings.HasSuffix(left, "&") && referenceTail.MatchString(right)
}

func coalesce(tokens []*Node) []*Node {
	var out []*Node
	var open *Node
	last := ""
	for _, token := range tokens {
		if token.Kind != Text {
			open = nil
			out = append(out, token)
			continue
		}
		if open == nil || open.literal != token.literal || splitsReference(last, token.Raw) {
			open = &Node{Kind: Text, literal: token.literal}
			out = append(out, open)
		}
		open.Raw += token.Raw
		last = token.Raw
	}
	return out
}

func mergeText(parts []*Node) []*Node {
	var out []*Node
	var open *Node
	last := ""
	for _, part := range parts {
		if part.Kind != Text {
			open = nil
			out = append(out, part)
			continue
		}
		if part.Raw == "" {
			continue
		}
		if open == nil || splitsReference(last, part.Raw) {
			open = &Node{Kind: Text}
			out = append(out, open)
		}
		open.Raw += part.Raw
		last = part.Raw
	}
	return out
}

func sourceOf(token *Node) string {
	switch token.Kind {
	case Text:
		return token.Raw
	case SoftBreak, LineBreak:
		return "\n"
	}
	return "\ufffc"
}

func emphasisSource(tokens []*Node) string {
	var b strings.Builder
	for _, token := range tokens {
		b.WriteString(sourceOf(token))
	}
	return b.String()
}

func (e *emphasis) split(text, source string, start int) {
	for pos := 0; pos < len(text); {
		end := pos + strings.IndexAny(text[pos:]+"*", "*_")
		if end > pos {
			e.parts = append(e.parts, &Node{Kind: Text, Raw: text[pos:end]})
			pos = end
			continue
		}
		marker := text[pos]
		size := runLength(text, pos, marker)
		opens, closes := flanking(source, start+pos, size, marker)
		if opens || closes {
			e.delimiters = append(e.delimiters, &delimiter{
				index: len(e.parts), marker: marker, length: size, original: size, opens: opens, closes: closes,
			})
		}
		e.parts = append(e.parts, &Node{Kind: Text, Raw: text[pos : pos+size]})
		pos += size
	}
}

func alphanumeric(r rune) bool { return r != '_' && pytext.IsWord(r) }

func flanking(source string, start, size int, marker byte) (opens, closes bool) {
	before, after := runeBefore(source, start), runeAt(source, start+size)
	if marker == '_' && alphanumeric(before) && alphanumeric(after) {
		return false, false
	}
	spaceBefore, spaceAfter := pytext.IsSpace(before), pytext.IsSpace(after)
	markBefore := !spaceBefore && !alphanumeric(before)
	markAfter := !spaceAfter && !alphanumeric(after)
	opens = !spaceAfter && (!markAfter || spaceBefore || markBefore)
	closes = !spaceBefore && (!markBefore || spaceAfter || markAfter)
	return opens, closes
}

func compatible(opener, closer *delimiter) bool {
	if !opener.closes && !closer.opens {
		return true
	}
	return (opener.original+closer.original)%3 != 0 || opener.original%3 == 0 && closer.original%3 == 0
}

func hasContent(parts []*Node) bool {
	return slices.ContainsFunc(parts, func(n *Node) bool { return n.Kind != Text || n.Raw != "" })
}

func (e *emphasis) pairDense() bool {
	if len(e.delimiters) < 4 || len(e.parts) != len(e.delimiters)*2 {
		return false
	}
	for i, d := range e.delimiters {
		if d.marker != e.delimiters[0].marker || d.length != 1 || d.index != i*2 ||
			e.parts[d.index].Kind != Text || e.parts[d.index+1].Kind != Text {
			return false
		}
	}
	pairs := len(e.delimiters) / 2
	var out []*Node
	for i := range pairs {
		opener, closer := e.delimiters[i*2], e.delimiters[i*2+1]
		if !opener.opens || !closer.closes || !compatible(opener, closer) ||
			!hasContent(e.parts[opener.index+1:closer.index]) {
			return false
		}
		if i > 0 {
			out = append(out, e.parts[opener.index-1])
		}
		out = append(out, &Node{Kind: Emphasis, Children: []*Node{e.parts[opener.index+1]}})
	}
	e.parts = append(out, e.parts[e.delimiters[pairs*2-1].index+1:]...)
	return true
}

func (e *emphasis) pair(remaining int) {
	bottoms := map[openerKey]int{}
	for at := 0; at < len(e.delimiters); {
		closer := e.delimiters[at]
		if !closer.closes || closer.length == 0 {
			at++
			continue
		}
		key := openerKey{closer.marker, closer.length % 3, closer.opens}
		from := e.opener(at, bottoms[key])
		if from < 0 {
			bottoms[key] = at
			at++
			continue
		}
		opener := e.delimiters[from]
		if !e.join(from, at, remaining) {
			at++
			continue
		}
		if opener.opens || closer.closes {
			at = max(from, bottoms[key])
		} else {
			at++
		}
	}
}

func (e *emphasis) opener(at, bottom int) int {
	closer := e.delimiters[at]
	for i := at - 1; i >= bottom; i-- {
		opener := e.delimiters[i]
		if opener.marker == closer.marker && opener.opens && opener.length > 0 && compatible(opener, closer) {
			return i
		}
	}
	return -1
}

func (e *emphasis) join(from, to, remaining int) bool {
	opener, closer := e.delimiters[from], e.delimiters[to]
	left, right := e.parts[opener.index], e.parts[closer.index]
	children := slices.Clone(e.parts[opener.index+1 : closer.index])
	if left.Raw == "" || right.Raw == "" || !hasContent(children) || remaining > 0 && depthOf(children) >= remaining {
		return false
	}
	size, kind := 1, Emphasis
	if min(opener.length, closer.length, len(left.Raw), len(right.Raw)) >= 2 {
		size, kind = 2, Strong
	}
	left.Raw = left.Raw[:len(left.Raw)-size]
	right.Raw = right.Raw[size:]
	removed := closer.index - opener.index - 2
	e.parts = slices.Replace(e.parts, opener.index+1, closer.index, &Node{Kind: kind, Children: children})
	if removed != 0 {
		for _, inner := range e.delimiters[from+1 : to] {
			inner.length = 0
		}
		for _, later := range e.delimiters[to:] {
			later.index -= removed
		}
	}
	opener.length -= size
	closer.length -= size
	opener.opens = opener.opens && opener.length > 0
	closer.closes = closer.closes && closer.length > 0
	return true
}
