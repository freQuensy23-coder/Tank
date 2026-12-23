package pytext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	capitalSigma = 'Σ'
	finalSigma   = 'ς'
	dottedI      = 'İ'
)

func Lower(s string) string {
	return lowerFrom(s, 0)
}

func Upper(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		writeCased(&b, r, specialUpper, unicode.ToUpper)
	}
	return b.String()
}

func Capitalize(s string) string {
	if s == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(s)
	var b strings.Builder
	writeCased(&b, first, specialTitle, unicode.ToTitle)
	return b.String() + lowerFrom(s, size)
}

func CaseFold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		writeCased(&b, r, specialFold, foldRune)
	}
	return b.String()
}

func writeCased(b *strings.Builder, r rune, special map[rune]string, simple func(rune) rune) {
	if r >= utf8.RuneSelf {
		if text, ok := special[r]; ok {
			b.WriteString(text)
			return
		}
	}
	b.WriteRune(simple(r))
}

func foldRune(r rune) rune {
	switch {
	case r >= 0x13a0 && r <= 0x13f5:
		return r
	case r >= 0x13f8 && r <= 0x13fd:
		return r - 8
	case r >= 0xab70 && r <= 0xabbf:
		return r - 0xab70 + 0x13a0
	}
	return unicode.ToLower(r)
}

func lowerFrom(s string, start int) string {
	var b strings.Builder
	b.Grow(len(s) - start)
	for i, r := range s[start:] {
		switch r {
		case capitalSigma:
			if endsWord(s, start+i) {
				b.WriteRune(finalSigma)
			} else {
				b.WriteRune('σ')
			}
		case dottedI:
			b.WriteString("i̇")
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func endsWord(s string, at int) bool {
	before, after := s[:at], s[at+utf8.RuneLen(capitalSigma):]
	preceded := false
	for before != "" {
		r, size := utf8.DecodeLastRuneInString(before)
		before = before[:len(before)-size]
		if !isCaseIgnorable(r) {
			preceded = isCased(r)
			break
		}
	}
	if !preceded {
		return false
	}
	for _, r := range after {
		if !isCaseIgnorable(r) {
			return !isCased(r)
		}
	}
	return true
}

func isCased(r rune) bool {
	return unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

func isCaseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', 0xb7, 0x387, 0x55f, 0x5f4, 0x2018, 0x2019, 0x2024, 0x2027,
		0xfe13, 0xfe52, 0xfe55, 0xff07, 0xff0e, 0xff1a:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}
