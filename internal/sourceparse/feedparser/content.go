package feedparser

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

func looksLikeHTML(text string) bool {
	if !closingTag.MatchString(text) && !anyEntity.MatchString(text) {
		return false
	}
	for _, match := range anyTag.FindAllStringSubmatch(text, -1) {
		if !acceptableElements[pytext.Lower(match[1])] {
			return false
		}
	}
	for _, match := range namedEntity.FindAllStringSubmatch(text, -1) {
		if _, ok := entityCodes[match[1]]; !ok {
			return false
		}
	}
	return true
}

func mapContentType(kind string) string {
	switch kind = pytext.Lower(kind); kind {
	case "text", "plain":
		return plainType
	case "html":
		return htmlType
	case "xhtml":
		return xhtmlType
	}
	return kind
}

func isHTML(kind string) bool {
	kind = mapContentType(kind)
	return kind == xhtmlType || kind == htmlType
}

func fixEncoding(text string) string {
	narrow := make([]byte, 0, len(text))
	ascii := true
	for _, r := range text {
		if r > 0xff {
			narrow = nil
			break
		}
		ascii = ascii && r < utf8.RuneSelf
		narrow = append(narrow, byte(r))
	}
	if ascii && narrow != nil {
		return text
	}
	if narrow != nil && utf8.Valid(narrow) {
		text = string(narrow)
	}
	return strings.Map(func(r rune) rune {
		if mapped, ok := windowsRunes[r]; ok {
			return mapped
		}
		return r
	}, text)
}

func decodeBase64(text string) (decoded string, ok bool) {
	symbols := make([]byte, 0, len(text))
	padding, padded := 0, false
	for i := 0; i < len(text) && !padded; i++ {
		c := text[i]
		if isAlnum(c) || c == '+' || c == '/' {
			symbols = append(symbols, c)
			padding = 0
		} else if c == '=' {
			padding++
			padded = len(symbols)%4 >= 2 && len(symbols)%4+padding >= 4
		}
	}
	if len(symbols)%4 != 0 && !padded {
		return "", false
	}
	data, err := base64.RawStdEncoding.DecodeString(string(symbols))
	return string(data), err == nil && utf8.Valid(data)
}
