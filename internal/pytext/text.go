package pytext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

func Repr(v any) string {
	return pyrepr.Value(v)
}

func IsSpace(r rune) bool {
	return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f
}

func IsWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || r >= 0x2ebf0 && r <= 0x2ee5d
}

func IsWordBoundary(s string, byteIndex int) bool {
	before, after := false, false
	if byteIndex > 0 && byteIndex <= len(s) {
		r, _ := utf8.DecodeLastRuneInString(s[:byteIndex])
		before = IsWord(r)
	}
	if byteIndex >= 0 && byteIndex < len(s) {
		r, _ := utf8.DecodeRuneInString(s[byteIndex:])
		after = IsWord(r)
	}
	return before != after
}

func Strip(s string) string  { return strings.TrimFunc(s, IsSpace) }
func RStrip(s string) string { return strings.TrimRightFunc(s, IsSpace) }
func LStrip(s string) string { return strings.TrimLeftFunc(s, IsSpace) }

func StripChars(s, chars string) string {
	return strings.Trim(s, chars)
}

func Fields(s string) []string {
	return strings.FieldsFunc(s, IsSpace)
}

func CollapseSpace(s string) string {
	return strings.Join(Fields(s), " ")
}

func SplitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		end := i
		i += size
		if !isLineBreak(r) {
			continue
		}
		if r == '\r' && i < len(s) && s[i] == '\n' {
			i++
		}
		lines = append(lines, s[start:end])
		start = i
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func isLineBreak(r rune) bool {
	return r >= '\n' && r <= '\r' || r >= 0x1c && r <= 0x1e || r == 0x85 || r == 0x2028 || r == 0x2029
}

func Len(s string) int {
	return utf8.RuneCountInString(s)
}

func Slice(s string, start, end int) string {
	length := Len(s)
	start, end = clampIndex(start, length), clampIndex(end, length)
	if start >= end {
		return ""
	}
	from := byteOffset(s, start)
	return s[from : from+byteOffset(s[from:], end-start)]
}

func clampIndex(index, length int) int {
	if index < 0 {
		index += length
	}
	return min(max(index, 0), length)
}

func byteOffset(s string, runes int) int {
	offset := 0
	for ; runes > 0 && offset < len(s); runes-- {
		_, size := utf8.DecodeRuneInString(s[offset:])
		offset += size
	}
	return offset
}

func UTF16Len(s string) int {
	units := 0
	for _, r := range s {
		units += runeUnits(r)
	}
	return units
}

func runeUnits(r rune) int {
	if r > 0xffff {
		return 2
	}
	return 1
}

func UTF16Prefix(s string, units int) string {
	for i, r := range s {
		units -= runeUnits(r)
		if units < 0 {
			return s[:i]
		}
	}
	return s
}

func ClipUTF16(s string, units int) string {
	if UTF16Len(s) <= units {
		return s
	}
	return UTF16Prefix(s, units-1) + "…"
}
