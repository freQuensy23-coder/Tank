package pytext

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type Opcode struct {
	Tag            string
	I1, I2, J1, J2 int
}

const (
	tagEqual   = "equal"
	tagReplace = "replace"
	tagDelete  = "delete"
	tagInsert  = "insert"

	autojunkLength = 200
)

type match struct{ a, b, size int }

type matcher[T comparable] struct {
	a, b    []T
	indexes map[T][]int
}

func newMatcher[T comparable](a, b []T) *matcher[T] {
	m := &matcher[T]{a: a, b: b, indexes: make(map[T][]int)}
	for i, item := range b {
		m.indexes[item] = append(m.indexes[item], i)
	}
	if len(b) >= autojunkLength {
		popular := len(b)/100 + 1
		for item, places := range m.indexes {
			if len(places) > popular {
				delete(m.indexes, item)
			}
		}
	}
	return m
}

func (m *matcher[T]) longest(alo, ahi, blo, bhi int, lengths, next []int) match {
	best := match{a: alo, b: blo}
	var used, filled []int
	for i := alo; i < ahi; i++ {
		filled = filled[:0]
		for _, j := range m.indexes[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := lengths[j] + 1
			next[j+1] = k
			filled = append(filled, j+1)
			if k > best.size {
				best = match{a: i - k + 1, b: j - k + 1, size: k}
			}
		}
		for _, j := range used {
			lengths[j] = 0
		}
		lengths, next = next, lengths
		used, filled = filled, used
	}
	for _, j := range used {
		lengths[j] = 0
	}
	for best.a > alo && best.b > blo && m.a[best.a-1] == m.b[best.b-1] {
		best.a, best.b, best.size = best.a-1, best.b-1, best.size+1
	}
	for best.a+best.size < ahi && best.b+best.size < bhi && m.a[best.a+best.size] == m.b[best.b+best.size] {
		best.size++
	}
	return best
}

func (m *matcher[T]) blocks() []match {
	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(m.a), 0, len(m.b)}}
	lengths, next := make([]int, len(m.b)+1), make([]int, len(m.b)+1)
	var found []match
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		best := m.longest(s.alo, s.ahi, s.blo, s.bhi, lengths, next)
		if best.size == 0 {
			continue
		}
		found = append(found, best)
		if s.alo < best.a && s.blo < best.b {
			queue = append(queue, span{s.alo, best.a, s.blo, best.b})
		}
		if best.a+best.size < s.ahi && best.b+best.size < s.bhi {
			queue = append(queue, span{best.a + best.size, s.ahi, best.b + best.size, s.bhi})
		}
	}
	slices.SortFunc(found, func(x, y match) int {
		return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b), cmp.Compare(x.size, y.size))
	})
	var merged []match
	current := match{}
	for _, block := range found {
		if current.a+current.size == block.a && current.b+current.size == block.b {
			current.size += block.size
			continue
		}
		if current.size > 0 {
			merged = append(merged, current)
		}
		current = block
	}
	if current.size > 0 {
		merged = append(merged, current)
	}
	return append(merged, match{a: len(m.a), b: len(m.b)})
}

func Ratio(a, b string) float64 {
	left, right := []rune(a), []rune(b)
	if len(left)+len(right) == 0 {
		return 1
	}
	matches := 0
	for _, block := range newMatcher(left, right).blocks() {
		matches += block.size
	}
	return 2 * float64(matches) / float64(len(left)+len(right))
}

func Opcodes(a, b []string) []Opcode {
	var codes []Opcode
	i, j := 0, 0
	for _, block := range newMatcher(a, b).blocks() {
		tag := ""
		switch {
		case i < block.a && j < block.b:
			tag = tagReplace
		case i < block.a:
			tag = tagDelete
		case j < block.b:
			tag = tagInsert
		}
		if tag != "" {
			codes = append(codes, Opcode{tag, i, block.a, j, block.b})
		}
		i, j = block.a+block.size, block.b+block.size
		if block.size > 0 {
			codes = append(codes, Opcode{tagEqual, block.a, i, block.b, j})
		}
	}
	return codes
}

func groupedOpcodes(codes []Opcode, context int) [][]Opcode {
	if len(codes) == 0 {
		return nil
	}
	codes = slices.Clone(codes)
	if first := &codes[0]; first.Tag == tagEqual {
		first.I1, first.J1 = max(first.I1, first.I2-context), max(first.J1, first.J2-context)
	}
	if last := &codes[len(codes)-1]; last.Tag == tagEqual {
		last.I2, last.J2 = min(last.I2, last.I1+context), min(last.J2, last.J1+context)
	}
	var groups [][]Opcode
	var group []Opcode
	for _, code := range codes {
		if code.Tag == tagEqual && code.I2-code.I1 > 2*context {
			head := code
			head.I2, head.J2 = min(code.I2, code.I1+context), min(code.J2, code.J1+context)
			groups = append(groups, append(group, head))
			group = nil
			code.I1, code.J1 = max(code.I1, code.I2-context), max(code.J1, code.J2-context)
		}
		group = append(group, code)
	}
	if len(group) > 1 || len(group) == 1 && group[0].Tag != tagEqual {
		groups = append(groups, group)
	}
	return groups
}

func UnifiedDiff(a, b []string, fromFile, toFile string, context int) []string {
	groups := groupedOpcodes(Opcodes(a, b), context)
	if len(groups) == 0 {
		return nil
	}
	lines := []string{"--- " + fromFile, "+++ " + toFile}
	for _, group := range groups {
		first, last := group[0], group[len(group)-1]
		lines = append(lines, fmt.Sprintf("@@ -%s +%s @@", hunkRange(first.I1, last.I2), hunkRange(first.J1, last.J2)))
		for _, code := range group {
			if code.Tag == tagEqual {
				lines = appendPrefixed(lines, " ", a[code.I1:code.I2])
				continue
			}
			lines = appendPrefixed(lines, "-", a[code.I1:code.I2])
			lines = appendPrefixed(lines, "+", b[code.J1:code.J2])
		}
	}
	return lines
}

func appendPrefixed(lines []string, prefix string, added []string) []string {
	for _, line := range added {
		lines = append(lines, strings.Join([]string{prefix, line}, ""))
	}
	return lines
}

func hunkRange(start, stop int) string {
	switch length := stop - start; length {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return fmt.Sprint(start + 1)
	default:
		return fmt.Sprintf("%d,%d", start+1, length)
	}
}
