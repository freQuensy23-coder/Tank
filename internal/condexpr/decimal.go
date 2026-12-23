package condexpr

import (
	"cmp"
	"strconv"
	"strings"
	"unicode"
)

type numberKind int

const (
	invalid numberKind = iota
	unrepresentable
	finite
	infinite
	quietNaN
	signalingNaN
)

type number struct {
	kind     numberKind
	negative bool
	digits   string
	exponent int64
}

const maxExponentDigits = 18

func parseNumber(s string) number {
	s = asciiNumeric(s)
	n := number{}
	if s != "" && (s[0] == '+' || s[0] == '-') {
		n.negative = s[0] == '-'
		s = s[1:]
	}
	switch lower := strings.ToLower(s); {
	case lower == "inf" || lower == "infinity":
		n.kind = infinite
		return n
	case strings.HasPrefix(lower, "nan") && allDigits(lower[3:]):
		n.kind = quietNaN
		return n
	case strings.HasPrefix(lower, "snan") && allDigits(lower[4:]):
		n.kind = signalingNaN
		return n
	}
	mantissa, kind := s, finite
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mantissa = s[:i]
		if n.exponent, kind = parseExponent(s[i+1:]); kind == invalid {
			return number{}
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	if whole+fraction == "" || !allDigits(whole) || !allDigits(fraction) {
		return number{}
	}
	n.kind = kind
	n.exponent -= int64(len(fraction))
	n.digits = strings.TrimLeft(whole+fraction, "0")
	trimmed := strings.TrimRight(n.digits, "0")
	n.exponent += int64(len(n.digits) - len(trimmed))
	n.digits = trimmed
	return n
}

func parseExponent(s string) (int64, numberKind) {
	sign := int64(1)
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	if s == "" || !allDigits(s) {
		return 0, invalid
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return 0, finite
	}
	if len(s) > maxExponentDigits {
		return 0, unrepresentable
	}
	value, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, invalid
	}
	return sign * value, finite
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func asciiNumeric(s string) string {
	s = strings.TrimFunc(s, isSpace)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '_':
		case r < 0x80:
			b.WriteRune(r)
		default:
			b.WriteByte(digitOf(r))
		}
	}
	return b.String()
}

func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func digitOf(r rune) byte {
	for _, block := range unicode.Nd.R16 {
		if r >= rune(block.Lo) && r <= rune(block.Hi) {
			return byte('0' + (r-rune(block.Lo))%10)
		}
	}
	for _, block := range unicode.Nd.R32 {
		if r >= rune(block.Lo) && r <= rune(block.Hi) {
			return byte('0' + (r-rune(block.Lo))%10)
		}
	}
	return '?'
}

func (n number) sign() int {
	switch {
	case n.digits == "":
		return 0
	case n.negative:
		return -1
	}
	return 1
}

func compareNumbers(a, b number) int {
	if order := cmp.Compare(a.sign(), b.sign()); order != 0 || a.sign() == 0 {
		return order
	}
	order := cmp.Compare(int64(len(a.digits))+a.exponent, int64(len(b.digits))+b.exponent)
	if order == 0 {
		order = strings.Compare(a.digits, b.digits)
	}
	return order * a.sign()
}
