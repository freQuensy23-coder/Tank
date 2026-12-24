package pipeline

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

func hasWord(text, name string) bool {
	if name == "" {
		return false
	}
	previous := ' '
	for at, current := range text {
		if !pytext.IsWord(previous) {
			if size, ok := matchPrefix(text[at:], name); ok {
				after, width := utf8.DecodeRuneInString(text[at+size:])
				if width == 0 || !pytext.IsWord(after) {
					return true
				}
			}
		}
		previous = current
	}
	return false
}

func matchPrefix(text, name string) (size int, ok bool) {
	for _, want := range name {
		got, width := utf8.DecodeRuneInString(text[size:])
		if width == 0 || !sameLetter(want, got) {
			return 0, false
		}
		size += width
	}
	return size, true
}

func sameLetter(a, b rune) bool {
	if a == b || dotless(a) && dotless(b) {
		return true
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

func dotless(r rune) bool { return strings.ContainsRune("iIıİ", r) }
