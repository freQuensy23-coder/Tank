package mistune

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	punctuation     = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"
	asciiWhitespace = " \t\n\r\f"
	urlSafe         = ":/?#@!$&()*+,;=%_.-~"
	upperHex        = "0123456789ABCDEF"
)

var reference = regexp.MustCompile(`&(?:#[0-9]{1,7};|#[xX][0-9a-fA-F]+;|[^\t\n\f <&#;]{1,32};)`)

func Unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	return reference.ReplaceAllStringFunc(s, pytext.UnescapeHTML)
}

func escapeURL(link string) string {
	var b strings.Builder
	link = Unescape(link)
	for i := range len(link) {
		c := link[i]
		if isAlphanumeric(c) || strings.IndexByte(urlSafe, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&15])
	}
	return b.String()
}

func unescapeChars(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if escapedAt(s, i) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapedAt(s string, i int) bool {
	return s[i] == '\\' && i+1 < len(s) && isPunctuation(s[i+1])
}

func isPunctuation(c byte) bool { return strings.IndexByte(punctuation, c) >= 0 }

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isAlphanumeric(c byte) bool { return isLetter(c) || c >= '0' && c <= '9' }

func unikey(s string) string {
	return pytext.Upper(pytext.Lower(pytext.CollapseSpace(s)))
}

func runLength(s string, pos int, c byte) int {
	n := 0
	for pos+n < len(s) && s[pos+n] == c {
		n++
	}
	return n
}

func skipBlanks(s string, pos int) int {
	for pos < len(s) && isBlank(s[pos]) {
		pos++
	}
	return pos
}

func skipSpace(s string, pos int) int {
	return len(s) - len(pytext.LStrip(s[pos:]))
}

func skipASCIISpace(s string, pos int) int {
	for pos < len(s) && strings.IndexByte(asciiWhitespace, s[pos]) >= 0 {
		pos++
	}
	return pos
}

func tail(s string, pos int) string {
	if pos >= len(s) {
		return ""
	}
	return s[pos:]
}

func between(s string, start, end int) string {
	end = min(end, len(s))
	if start >= end {
		return ""
	}
	return s[start:end]
}

func nextLine(s string, pos int) int {
	if at := strings.IndexByte(tail(s, pos), '\n'); at >= 0 {
		return pos + at + 1
	}
	return len(s)
}

func contentEnd(s string, pos int) int {
	if at := strings.IndexByte(tail(s, pos), '\n'); at >= 0 {
		return pos + at
	}
	return len(s)
}

func mapLines(s string, change func(line string) string) string {
	var b strings.Builder
	for start := 0; start < len(s); {
		end := nextLine(s, start)
		b.WriteString(change(s[start:end]))
		start = end
	}
	return b.String()
}

func trimIndent(s string, most int) string {
	return mapLines(s, func(line string) string {
		return line[min(runLength(line, 0, ' '), most):]
	})
}

func leadingTab(line string) (spaces int, ok bool) {
	spaces = runLength(line, 0, ' ')
	return spaces, spaces <= 3 && spaces < len(line) && line[spaces] == '\t'
}

func expandLeadingTab(s string, width int) string {
	return mapLines(s, func(line string) string {
		spaces, ok := leadingTab(line)
		if !ok {
			return line
		}
		return strings.Repeat(" ", max(spaces, width)) + line[spaces+1:]
	})
}

func expandTab(s string) string {
	return mapLines(s, func(line string) string {
		spaces, ok := leadingTab(line)
		if !ok {
			return line
		}
		return strings.Repeat(" ", spaces+4) + line[spaces+1:]
	})
}

func stripEnd(s string) string {
	end := len(pytext.RStrip(s))
	if at := strings.IndexByte(s[end:], '\n'); at >= 0 {
		return s[:end+at] + "\n"
	}
	return s
}

func runeBefore(s string, pos int) rune {
	if pos <= 0 {
		return '\n'
	}
	r, _ := utf8.DecodeLastRuneInString(s[:pos])
	return r
}

func runeAt(s string, pos int) rune {
	if pos >= len(s) {
		return '\n'
	}
	r, _ := utf8.DecodeRuneInString(s[pos:])
	return r
}
