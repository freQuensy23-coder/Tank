package sources

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

type pair struct{ name, value string }

func queryOf(address string) ([]pair, error) {
	parts, err := pyurl.Split(address)
	if err != nil {
		return nil, err
	}
	var pairs []pair
	for _, written := range strings.Split(parts.Query, "&") {
		name, value, _ := strings.Cut(written, "=")
		if value != "" {
			pairs = set(pairs, unquoted(name), unquoted(value))
		}
	}
	return pairs, nil
}

func set(pairs []pair, name, value string) []pair {
	for i := range pairs {
		if pairs[i].name == name {
			pairs[i].value = value
			return pairs
		}
	}
	return append(pairs, pair{name, value})
}

func get(pairs []pair, name string) (string, bool) {
	for _, p := range pairs {
		if p.name == name {
			return p.value, true
		}
	}
	return "", false
}

func number(pairs []pair, name string, fallback int) (int, error) {
	text, ok := get(pairs, name)
	if !ok {
		return fallback, nil
	}
	return strconv.Atoi(pytext.Strip(text))
}

func unquoted(text string) string {
	text = strings.ReplaceAll(text, "+", " ")
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if c, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil && isHex(text[i+1]) {
				out.WriteByte(byte(c))
				i += 2
				continue
			}
		}
		out.WriteByte(text[i])
	}
	return strings.ToValidUTF8(out.String(), "\uFFFD")
}

func isHex(c byte) bool { return strings.IndexByte(hexDigits, c) >= 0 }

func withQuery(address, name, value string) (string, error) {
	pairs, err := queryOf(address)
	if err != nil {
		return "", err
	}
	parts, err := pyurl.Split(address)
	if err != nil {
		return "", err
	}
	written := make([]string, 0, len(pairs)+1)
	for _, p := range set(pairs, name, value) {
		written = append(written, url.QueryEscape(p.name)+"="+url.QueryEscape(p.value))
	}
	parts.Query = strings.Join(written, "&")
	return parts.String(), nil
}

func whole(value any) (int, error) {
	return strconv.Atoi(pytext.Strip(record.PyStr(value)))
}
