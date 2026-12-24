package store

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

const unreadable = "\uFFFD"

func CleanText(s string) string {
	if utf8.ValidString(s) && !strings.Contains(s, "\x00") {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case s[i] == 0:
		case r == utf8.RuneError && size == 1 && surrogateAt(s, i):
			size = 3
		case r == utf8.RuneError && size == 1:
			out.WriteString(unreadable)
		default:
			out.WriteString(s[i : i+size])
		}
		i += size
	}
	return out.String()
}

func surrogateAt(s string, i int) bool {
	return i+2 < len(s) && s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] <= 0xbf && s[i+2] >= 0x80 && s[i+2] <= 0xbf
}

func CleanJSON(raw []byte) []byte {
	text := []byte(CleanText(string(raw)))
	if !bytes.Contains(text, []byte(`\u`)) {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); {
		if text[i] != '\\' {
			out = append(out, text[i])
			i++
			continue
		}
		unit, ok := escapedUnit(text, i)
		if !ok {
			end := min(i+2, len(text))
			out = append(out, text[i:end]...)
			i = end
			continue
		}
		low, paired := escapedUnit(text, i+6)
		switch {
		case unit >= 0xd800 && unit <= 0xdbff && paired && low >= 0xdc00 && low <= 0xdfff:
			out = append(out, text[i:i+12]...)
			i += 12
			continue
		case unit != 0 && (unit < 0xd800 || unit > 0xdfff):
			out = append(out, text[i:i+6]...)
		}
		i += 6
	}
	return out
}

func escapedUnit(text []byte, at int) (uint64, bool) {
	if at+6 > len(text) || text[at] != '\\' || text[at+1] != 'u' {
		return 0, false
	}
	unit, err := strconv.ParseUint(string(text[at+2:at+6]), 16, 16)
	return unit, err == nil
}
