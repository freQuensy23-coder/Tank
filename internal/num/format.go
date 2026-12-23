package num

import (
	"math"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

type layout struct {
	plus      bool
	comma     bool
	precision int
	verb      byte
}

const noPrecision = -1

func parseSpec(spec string, value string) (layout, error) {
	l := layout{precision: noPrecision}
	rest := spec
	rest, l.plus = strings.CutPrefix(rest, "+")
	if !l.plus {
		rest = strings.TrimPrefix(rest, "-")
	}
	rest, l.comma = strings.CutPrefix(rest, ",")
	if tail, found := strings.CutPrefix(rest, "."); found {
		end := 0
		for end < len(tail) && tail[end] >= '0' && tail[end] <= '9' {
			end++
		}
		precision, err := strconv.Atoi(tail[:end])
		if err != nil {
			return l, invalidSpec(spec, value)
		}
		l.precision, rest = precision, tail[end:]
	}
	if len(rest) != 1 || !strings.Contains("feg%", rest) {
		return l, invalidSpec(spec, value)
	}
	l.verb = rest[0]
	return l, nil
}

func invalidSpec(spec, value string) error {
	if value == "decimal.Decimal" {
		return fault.Value("invalid format string")
	}
	return fault.Value("Invalid format specifier %s for object of type '%s'", pyrepr.String(spec), value)
}

func (l layout) assemble(negative bool, whole, tail string) string {
	sign := ""
	if negative {
		sign = "-"
	} else if l.plus {
		sign = "+"
	}
	if l.comma {
		whole = groupThousands(whole)
	}
	return sign + whole + tail
}

func FormatFloat(f float64, spec string) (string, error) {
	l, err := parseSpec(spec, "float")
	if err != nil {
		return "", err
	}
	suffix := ""
	if l.verb == '%' {
		f *= 100
		suffix = "%"
	}
	if math.IsNaN(f) {
		return l.assemble(false, "nan", suffix), nil
	}
	if math.IsInf(f, 0) {
		return l.assemble(f < 0, "inf", suffix), nil
	}
	precision := l.precision
	if precision == noPrecision {
		precision = 6
	}
	magnitude := math.Abs(f)
	text := ""
	switch l.verb {
	case 'e':
		text = strconv.FormatFloat(magnitude, 'e', precision, 64)
	case 'g':
		text = general(magnitude, max(precision, 1))
	default:
		text = strconv.FormatFloat(magnitude, 'f', precision, 64)
	}
	end := strings.IndexAny(text, ".e")
	if end < 0 {
		end = len(text)
	}
	return l.assemble(math.Signbit(f), text[:end], text[end:]+suffix), nil
}

func general(magnitude float64, precision int) string {
	scientific := strconv.FormatFloat(magnitude, 'e', precision-1, 64)
	mantissa, power, _ := strings.Cut(scientific, "e")
	exponent, _ := strconv.Atoi(power)
	if exponent < -4 || exponent >= precision {
		return trimFraction(mantissa) + "e" + power
	}
	return trimFraction(strconv.FormatFloat(magnitude, 'f', precision-1-exponent, 64))
}

func trimFraction(text string) string {
	if !strings.Contains(text, ".") {
		return text
	}
	return strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
}

func Format(d Dec, spec string) (string, error) {
	l, err := parseSpec(spec, "decimal.Decimal")
	if err != nil {
		return "", err
	}
	digits, exponent := digitsOf(d), d.Exp()
	if l.verb == '%' {
		exponent += 2
	}
	precision := l.precision
	fixed := l.verb == 'f' || l.verb == '%'
	if precision != noPrecision {
		switch {
		case fixed:
			digits, exponent = roundTo(digits, exponent, -precision)
		case l.verb == 'e' && !d.IsZero():
			digits, exponent = roundDigits(digits, exponent, precision+1)
		case l.verb == 'g' && len(digits) > max(precision, 1):
			digits, exponent = roundDigits(digits, exponent, max(precision, 1))
		}
	}
	if fixed && d.IsZero() && exponent > 0 {
		exponent = 0
	}
	left := exponent + len(digits)
	point := left
	if l.verb == 'e' {
		point = 1
		if d.IsZero() && precision != noPrecision {
			point = 1 - precision
		}
	} else if l.verb == 'g' && (exponent > 0 || left <= -6) {
		point = 1
	}
	whole, fraction := splitDigits(digits, point)
	tail := ""
	if fraction != "" {
		tail = "." + fraction
	}
	if scale := left - point; scale != 0 || l.verb == 'e' {
		tail += "e" + signed(scale)
	}
	if l.verb == '%' {
		tail += "%"
	}
	return l.assemble(strings.HasPrefix(d.String(), "-"), whole, tail), nil
}

func signed(n int) string {
	if n < 0 {
		return strconv.Itoa(n)
	}
	return "+" + strconv.Itoa(n)
}

func splitDigits(digits string, point int) (whole, fraction string) {
	switch {
	case point <= 0:
		return "0", strings.Repeat("0", -point) + digits
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits)), ""
	}
	return digits[:point], digits[point:]
}

func roundDigits(digits string, exponent, keep int) (string, int) {
	if len(digits) <= keep {
		return digits + strings.Repeat("0", keep-len(digits)), exponent - (keep - len(digits))
	}
	rounded, scale := roundTo(digits, exponent, exponent+len(digits)-keep)
	if len(rounded) > keep {
		return rounded[:keep], scale + 1
	}
	return rounded, scale
}

func roundTo(digits string, exponent, target int) (string, int) {
	if digits == "0" {
		return digits, target
	}
	if exponent >= target {
		return digits + strings.Repeat("0", exponent-target), target
	}
	drop := target - exponent
	kept, dropped := "0", digits
	if drop < len(digits) {
		kept, dropped = digits[:len(digits)-drop], digits[len(digits)-drop:]
	} else if drop > len(digits) {
		return "0", target
	}
	tail := strings.TrimRight(dropped[1:], "0")
	odd := (kept[len(kept)-1]-'0')%2 == 1
	if dropped[0] > '5' || dropped[0] == '5' && (tail != "" || odd) {
		kept = Add(pydec.MustParse(kept), pydec.FromInt(1)).String()
	}
	return kept, target
}
