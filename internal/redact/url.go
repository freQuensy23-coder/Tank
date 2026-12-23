package redact

import (
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type urlParts struct{ scheme, netloc, path, query, fragment string }

var futureAddress = regexp.MustCompile(`^v[a-fA-F0-9]+\..+$`)

func Quote(value string) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("_.-~", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}

func quotePlus(value string) string {
	return strings.ReplaceAll(Quote(value), "%20", "+")
}

func unhex(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func Unquote(value string) string {
	if !strings.Contains(value, "%") {
		return value
	}
	var out strings.Builder
	for start := 0; start < len(value); {
		end := start
		ascii := value[start] < utf8.RuneSelf
		for end < len(value) && (value[end] < utf8.RuneSelf) == ascii {
			end++
		}
		if ascii {
			out.WriteString(decodeReplace(unquoteBytes(value[start:end])))
		} else {
			out.WriteString(value[start:end])
		}
		start = end
	}
	return out.String()
}

func unquoteBytes(value string) []byte {
	out := make([]byte, 0, len(value))
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) {
			high, okHigh := unhex(value[i+1])
			low, okLow := unhex(value[i+2])
			if okHigh && okLow {
				out = append(out, high<<4|low)
				i += 2
				continue
			}
		}
		out = append(out, value[i])
	}
	return out
}

func decodeReplace(data []byte) string {
	var out strings.Builder
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size == 1 {
			size = truncatedLength(data)
		}
		out.WriteRune(r)
		data = data[size:]
	}
	return out.String()
}

func truncatedLength(data []byte) int {
	lead := data[0]
	need, low, high := 0, byte(0x80), byte(0xBF)
	switch {
	case 0xC2 <= lead && lead <= 0xDF:
		need = 1
	case 0xE0 <= lead && lead <= 0xEF:
		need = 2
	case 0xF0 <= lead && lead <= 0xF4:
		need = 3
	}
	switch lead {
	case 0xE0:
		low = 0xA0
	case 0xED:
		high = 0x9F
	case 0xF0:
		low = 0x90
	case 0xF4:
		high = 0x8F
	}
	size := 1
	for size <= need && size < len(data) && low <= data[size] && data[size] <= high {
		size++
		low, high = 0x80, 0xBF
	}
	return size
}

func splitURL(raw string) (urlParts, bool) {
	raw = strings.TrimLeftFunc(raw, func(r rune) bool { return r <= ' ' })
	raw = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(raw)
	var parts urlParts
	if i := strings.IndexByte(raw, ':'); i > 0 && isScheme(raw[:i]) {
		parts.scheme, raw = strings.ToLower(raw[:i]), raw[i+1:]
	}
	if strings.HasPrefix(raw, "//") {
		raw = raw[2:]
		end := strings.IndexAny(raw, "/?#")
		if end < 0 {
			end = len(raw)
		}
		parts.netloc, raw = raw[:end], raw[end:]
		if !validNetloc(parts.netloc) {
			return parts, false
		}
	}
	raw, parts.fragment, _ = strings.Cut(raw, "#")
	parts.path, parts.query, _ = strings.Cut(raw, "?")
	return parts, true
}

func isScheme(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		letter := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if !letter && (i == 0 || (c < '0' || c > '9') && strings.IndexByte("+-.", c) < 0) {
			return false
		}
	}
	return true
}

func validNetloc(netloc string) bool {
	if strings.Contains(netloc, "[") != strings.Contains(netloc, "]") {
		return false
	}
	if strings.Contains(netloc, "[") {
		host := netloc[strings.LastIndexByte(netloc, '@')+1:]
		before, rest, open := strings.Cut(host, "[")
		if open {
			address, port, _ := strings.Cut(rest, "]")
			if before != "" || port != "" && port[0] != ':' || !validBracketedHost(address) {
				return false
			}
		} else {
			address, _, _ := strings.Cut(host, ":")
			if !validBracketedHost(address) {
				return false
			}
		}
	}
	plain := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	folded := norm.NFKC.String(plain)
	return folded == plain || !strings.ContainsAny(folded, "/?#@:")
}

func validBracketedHost(host string) bool {
	if strings.HasPrefix(host, "v") {
		return futureAddress.MatchString(host)
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.Is6()
}

func (p urlParts) join() string {
	out := p.path
	if p.netloc != "" {
		if out != "" && out[0] != '/' {
			out = "/" + out
		}
		out = "//" + p.netloc + out
	}
	if p.scheme != "" {
		out = p.scheme + ":" + out
	}
	if p.query != "" {
		out += "?" + p.query
	}
	if p.fragment != "" {
		out += "#" + p.fragment
	}
	return out
}

func parseQuery(query string) [][2]string {
	var pairs [][2]string
	for _, item := range strings.Split(query, "&") {
		if item == "" {
			continue
		}
		key, value, _ := strings.Cut(item, "=")
		pairs = append(pairs, [2]string{
			Unquote(strings.ReplaceAll(key, "+", " ")),
			Unquote(strings.ReplaceAll(value, "+", " ")),
		})
	}
	return pairs
}

func URLPassword(raw string) string {
	parts, ok := splitURL(raw)
	if !ok {
		return ""
	}
	at := strings.LastIndexByte(parts.netloc, '@')
	if at < 0 {
		return ""
	}
	_, password, _ := strings.Cut(parts.netloc[:at], ":")
	return password
}
