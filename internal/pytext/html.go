package pytext

import (
	"html"
	"strings"
	"unicode/utf8"
)

const (
	maxEntityRunes = 32
	maxRune        = 0x10ffff
)

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

func EscapeHTML(s string) string {
	return escaper.Replace(s)
}

func UnescapeHTML(s string) string {
	var b strings.Builder
	for {
		at := strings.IndexByte(s, '&')
		if at < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:at])
		s = s[at+1:]
		if reference, size := numericReference(s); size > 0 {
			b.WriteString(reference)
			s = s[size:]
			continue
		}
		name := entityCandidate(s)
		b.WriteString(resolveEntity(name))
		s = s[len(name):]
	}
}

func numericReference(s string) (text string, size int) {
	if !strings.HasPrefix(s, "#") {
		return "", 0
	}
	base, digits, start := 10, "0123456789", 1
	if len(s) > 1 && (s[1] == 'x' || s[1] == 'X') {
		base, digits, start = 16, "0123456789abcdefABCDEF", 2
	}
	end, code := start, 0
	for end < len(s) && strings.IndexByte(digits, s[end]) >= 0 {
		digit := strings.IndexByte("0123456789abcdef", s[end]|0x20)
		if s[end] <= '9' {
			digit = int(s[end] - '0')
		}
		code = min(code*base+digit, maxRune+1)
		end++
	}
	if end == start {
		return "", 0
	}
	if end < len(s) && s[end] == ';' {
		end++
	}
	return referencedText(code), end
}

const windows1252 = "€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ"

func referencedText(code int) string {
	switch {
	case code == 0, code >= 0xd800 && code <= 0xdfff, code > maxRune:
		return "\ufffd"
	case code == '\r':
		return "\r"
	case code >= 0x80 && code <= 0x9f:
		return string([]rune(windows1252)[code-0x80])
	case code >= 1 && code <= 8, code == 0xb, code >= 0xe && code <= 0x1f, code == 0x7f,
		code >= 0xfdd0 && code <= 0xfdef, code&0xfffe == 0xfffe:
		return ""
	}
	return string(rune(code))
}

func entityCandidate(s string) string {
	count := 0
	for i, r := range s {
		if strings.ContainsRune("\t\n\f <&#;", r) || count == maxEntityRunes {
			if r == ';' && count > 0 {
				return s[:i+1]
			}
			return s[:i]
		}
		count++
	}
	return s
}

func resolveEntity(name string) string {
	if text, ok := entity(name); ok {
		return text
	}
	for end := len(name); end > 0; {
		_, size := utf8.DecodeLastRuneInString(name[:end])
		end -= size
		if end < 2 {
			break
		}
		if text, ok := entity(name[:end]); ok {
			return text + name[end:]
		}
	}
	return "&" + name
}

func entity(name string) (string, bool) {
	switch name {
	case "nGt;":
		return "≫⃒", true
	case "nLt;":
		return "≪⃒", true
	}
	source := "&" + name
	text := html.UnescapeString(source)
	if name == "" || text == source {
		return "", false
	}
	if strings.HasSuffix(name, ";") {
		return text, text == ";" || !strings.HasSuffix(text, ";")
	}
	return text, utf8.RuneCountInString(text) == 1
}
