package toolargs

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	hidden  = "[internal reference omitted]"
	idTail  = 26
	hexMin  = 32
	hexMax  = 64
	wordMin = 20
)

var address = regexp.MustCompile(`https?://[^\s\x{0b}\x{1c}-\x{1f}\x{85}\p{Z}<>"]+`)

func outsideAddresses(text string, change func(string) string) string {
	var out strings.Builder
	add := func(part string) {
		if strings.HasPrefix(part, "http://") || strings.HasPrefix(part, "https://") {
			out.WriteString(part)
			return
		}
		out.WriteString(change(part))
	}
	last := 0
	for _, at := range address.FindAllStringIndex(text, -1) {
		add(text[last:at[0]])
		out.WriteString(text[at[0]:at[1]])
		last = at[1]
	}
	add(text[last:])
	return out.String()
}

func cleanText(text string) string { return outsideAddresses(text, hideIDs) }

func hideIDs(text string) string {
	var out strings.Builder
	last := 0
	for at := 0; at < len(text); {
		if size := opaqueAt(text, at); size > 0 {
			out.WriteString(text[last:at])
			out.WriteString(hidden)
			at += size
			last = at
			continue
		}
		_, width := utf8.DecodeRuneInString(text[at:])
		at += width
	}
	if last == 0 {
		return text
	}
	return out.String() + text[last:]
}

func hasID(text string) bool {
	for at := range text {
		if opaqueAt(text, at) > 0 {
			return true
		}
	}
	return false
}

func opaqueAt(text string, at int) int {
	if text[at] >= utf8.RuneSelf || !pytext.IsWordBoundary(text, at) {
		return 0
	}
	for _, match := range []func(string, int) int{recordID, wordID, hexID, uuid} {
		if size := match(text, at); size > 0 {
			return size
		}
	}
	return 0
}

func recordID(text string, at int) int {
	rest := text[at:]
	if len(rest) < len("ITM-")+idTail || rest[3] != '-' || !slices.Contains([]string{
		"ITM", "EVT", "OBS", "CLM", "EMS", "EDG", "MTA", "DEC", "OUT", "ALR", "CND", "STC", "CAL", "PRP", "DLV",
		"REQ", "CTR", "REV", "FIX", "SES",
	}, rest[:3]) {
		return 0
	}
	end := len("ITM-") + idTail
	if run(rest[4:end], isUpperOrDigit) != idTail {
		return 0
	}
	if rest[:3] == "OBS" && end < len(rest) && rest[end] == '.' {
		number := strings.TrimPrefix(rest[end+1:], "c")
		start := len(rest) - len(number)
		if digits := run(number, isDigit); digits > 0 && pytext.IsWordBoundary(text, at+start+digits) {
			return start + digits
		}
	}
	return bounded(text, at, end)
}

func wordID(text string, at int) int {
	name, _, found := strings.Cut(text[at:min(len(text), at+len("session_"))], "_")
	if !found || !slices.Contains([]string{
		"session", "agent", "skill", "call", "env", "file", "tgf", "web", "search", "evt", "itm", "clm", "obs",
		"ems", "mta", "dec", "cond", "prp",
	}, name) {
		return 0
	}
	start := at + len(name) + 1
	for length := run(text[start:], isWordOrDash); length >= wordMin; length-- {
		if pytext.IsWordBoundary(text, start+length) {
			return start + length - at
		}
	}
	return 0
}

func hexID(text string, at int) int {
	length := run(text[at:], isHex)
	if length < hexMin || length > hexMax {
		return 0
	}
	return bounded(text, at, length)
}

func uuid(text string, at int) int {
	end := at
	for i, length := range []int{8, 4, 4, 4, 12} {
		if i > 0 {
			if end >= len(text) || text[end] != '-' {
				return 0
			}
			end++
		}
		if run(text[end:min(len(text), end+length)], isHex) != length {
			return 0
		}
		end += length
	}
	return bounded(text, at, end-at)
}

func bounded(text string, at, size int) int {
	if pytext.IsWordBoundary(text, at+size) {
		return size
	}
	return 0
}

func run(text string, allowed func(byte) bool) int {
	for i := range len(text) {
		if !allowed(text[i]) {
			return i
		}
	}
	return len(text)
}

func isDigit(c byte) bool        { return c >= '0' && c <= '9' }
func isUpperOrDigit(c byte) bool { return isDigit(c) || c >= 'A' && c <= 'Z' }
func isHex(c byte) bool          { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
func isWordOrDash(c byte) bool {
	return isUpperOrDigit(c) || c >= 'a' && c <= 'z' || c == '_' || c == '-'
}
