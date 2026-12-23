package num

import (
	"encoding/json"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Dec = pydec.Dec

const (
	exact            = math.MaxInt32
	minDivisionDigit = 128
)

func FromAny(v any) (Dec, error) {
	switch x := v.(type) {
	case Dec:
		return x, nil
	case int:
		return pydec.FromInt(int64(x)), nil
	case int64:
		return pydec.FromInt(x), nil
	case json.Number:
		return parse(string(x))
	}
	return parse(record.PyStr(v))
}

func FromFloat(f float64) (Dec, error) {
	return parse(record.FloatRepr(f))
}

func parse(text string) (Dec, error) {
	text = pyrepr.ASCIIDigits(strings.ReplaceAll(strings.TrimFunc(text, isSpace), "_", ""))
	mantissa, exponent, found := strings.Cut(strings.ToLower(text), "e")
	if found {
		sign := ""
		if exponent != "" && (exponent[0] == '+' || exponent[0] == '-') {
			sign, exponent = exponent[:1], exponent[1:]
		}
		if exponent != "" && strings.Trim(exponent, "0") == "" {
			exponent = "0"
		} else {
			exponent = strings.TrimLeft(exponent, "0")
		}
		text = mantissa + "e" + sign + exponent
	}
	if strings.ContainsFunc(text, isSpace) {
		return Dec{}, conversionSyntax()
	}
	d, err := pydec.Parse(text)
	if err != nil {
		return Dec{}, conversionSyntax()
	}
	return d, nil
}

func conversionSyntax() error {
	return fault.Wrap(fault.InvalidOperation, nil, "[<class 'decimal.ConversionSyntax'>]")
}

func isSpace(r rune) bool {
	return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f
}

func Float(d Dec) float64 {
	f, _ := strconv.ParseFloat(d.String(), 64)
	return f
}

func Add(a, b Dec) Dec { return pydec.Add(a, b, exact) }
func Sub(a, b Dec) Dec { return pydec.Sub(a, b, exact) }
func Mul(a, b Dec) Dec { return pydec.Mul(a, b, exact) }

func Div(a, b Dec) (Dec, error) {
	if b.IsZero() {
		if a.IsZero() {
			return Dec{}, fault.Wrap(fault.InvalidOperation, nil, "[<class 'decimal.DivisionUndefined'>]")
		}
		return Dec{}, fault.Wrap(fault.DivisionByZero, nil, "[<class 'decimal.DivisionByZero'>]")
	}
	return pydec.Div(a, b, divisionDigits(a, b))
}

func divisionDigits(values ...Dec) int {
	highest, lowest := math.MinInt, math.MaxInt
	for _, d := range values {
		highest = max(highest, d.Exp()+len(digitsOf(d))-1)
		lowest = min(lowest, d.Exp())
	}
	return max(minDivisionDigit, 2*(highest-lowest+1)+32)
}

func Sum(values []Dec) Dec {
	total := pydec.FromInt(0)
	for _, d := range values {
		total = Add(total, d)
	}
	return total
}

func Mean(values []Dec) (Dec, error) {
	if len(values) == 0 {
		return Dec{}, noData()
	}
	ratio, ok := new(big.Rat).SetString(Sum(values).String())
	if !ok {
		return Dec{}, conversionSyntax()
	}
	ratio.Quo(ratio, new(big.Rat).SetInt64(int64(len(values))))
	numerator, denominator := pydec.MustParse(ratio.Num().String()), pydec.MustParse(ratio.Denom().String())
	return pydec.Div(numerator, denominator, divisionDigits(values...))
}

func FloatMean(values []float64) (float64, error) {
	if len(values) == 0 {
		return 0, noData()
	}
	special, finite := 0.0, true
	total, term := new(big.Rat), new(big.Rat)
	for _, f := range values {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			special += f
			finite = false
			continue
		}
		total.Add(total, term.SetFloat64(f))
	}
	if !finite {
		return special, nil
	}
	total.Quo(total, term.SetInt64(int64(len(values))))
	mean, _ := total.Float64()
	return mean, nil
}

func noData() error {
	return fault.Wrap(fault.StatisticsError, nil, "mean requires at least one data point")
}

func RoundHalfEven(f float64, digits int) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
		return f
	}
	_, power, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	exponent, _ := strconv.Atoi(power)
	if digits > 323 {
		return f
	}
	if digits >= 0 {
		rounded, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', digits, 64), 64)
		return rounded
	}
	if exponent+digits < -1 {
		return math.Copysign(0, f)
	}
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-digits)), nil)
	whole, _ := new(big.Float).SetFloat64(f).Int(nil)
	tail := new(big.Rat).Sub(new(big.Rat).SetFloat64(f), new(big.Rat).SetInt(whole))
	quotient, rest := new(big.Int).QuoRem(whole, unit, new(big.Int))
	twice := tail.Add(tail, new(big.Rat).SetInt(rest))
	twice.Abs(twice.Add(twice, twice))
	step := twice.Cmp(new(big.Rat).SetInt(unit))
	if step > 0 || step == 0 && quotient.Bit(0) == 1 {
		quotient.Add(quotient, big.NewInt(int64(math.Copysign(1, f))))
	}
	rounded, _ := new(big.Rat).SetInt(quotient.Mul(quotient, unit)).Float64()
	return math.Copysign(rounded, f)
}

func digitsOf(d Dec) string {
	text := strings.TrimPrefix(d.String(), "-")
	mantissa, _, _ := strings.Cut(text, "E")
	digits := strings.TrimLeft(strings.Replace(mantissa, ".", "", 1), "0")
	if digits == "" {
		return "0"
	}
	return digits
}

func groupThousands(whole string) string {
	var groups []string
	for len(whole) > 3 {
		groups = append(groups, whole[len(whole)-3:])
		whole = whole[:len(whole)-3]
	}
	slices.Reverse(groups)
	return strings.Join(append([]string{whole}, groups...), ",")
}
