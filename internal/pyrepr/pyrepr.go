package pyrepr

import (
	"fmt"
	"iter"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

type Items interface {
	Items() iter.Seq2[string, any]
}

type Dec = pydec.Dec

type integerText interface {
	String() string
	Int64() (int64, error)
	Float64() (float64, error)
}

func String(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(quote)
	for i := 0; i < len(s); {
		r, size := DecodeRune(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\udc%02x`, s[i])
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case IsPrintable(r):
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
		i += size
	}
	b.WriteByte(quote)
	return b.String()
}

func DecodeRune(s string) (r rune, size int) {
	r, size = utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 && len(s) >= 3 &&
		s[0] == 0xed && s[1] >= 0xa0 && s[1] <= 0xbf && s[2] >= 0x80 && s[2] <= 0xbf {
		return 0xd000 | rune(s[1]&0x3f)<<6 | rune(s[2]&0x3f), 3
	}
	return r, size
}

func IsPrintable(r rune) bool {
	return unicode.IsPrint(r) || r >= 0x2ffc && r <= 0x2fff || r == 0x31ef || r >= 0x2ebf0 && r <= 0x2ee5d
}

func ASCIIDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < utf8.RuneSelf || !unicode.IsDigit(r) {
			return r
		}
		first := r
		for unicode.IsDigit(first - 1) {
			first--
		}
		return '0' + (r-first)%10
	}, s)
}

func Float(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	if magnitude := math.Abs(f); magnitude != 0 && (magnitude < 1e-4 || magnitude >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	text := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

func Value(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		return boolean(x)
	case string:
		return String(x)
	case float64:
		return Float(x)
	case []byte:
		return byteString(x)
	case time.Time:
		return datetime(x)
	case pydec.Dec:
		return "Decimal('" + x.String() + "')"
	case integerText:
		return number(x)
	case Items:
		return mapping(x.Items())
	}
	return reflected(reflect.ValueOf(v))
}

func boolean(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func number(n integerText) string {
	text := n.String()
	if strings.ContainsAny(text, ".eE") {
		if f, err := n.Float64(); err == nil || math.IsInf(f, 0) {
			return Float(f)
		}
		return text
	}
	if text == "-0" {
		return "0"
	}
	return text
}

func byteString(data []byte) string {
	quote := byte('\'')
	if slices.Contains(data, '\'') && !slices.Contains(data, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte('b')
	b.WriteByte(quote)
	for _, c := range data {
		switch {
		case c == quote || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c >= ' ' && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

func datetime(t time.Time) string {
	t = t.UTC()
	parts := []int{t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute()}
	micros := t.Nanosecond() / 1000
	if t.Second() != 0 || micros != 0 {
		parts = append(parts, t.Second())
	}
	if micros != 0 {
		parts = append(parts, micros)
	}
	var b strings.Builder
	b.WriteString("datetime.datetime(")
	for _, part := range parts {
		b.WriteString(strconv.Itoa(part))
		b.WriteString(", ")
	}
	b.WriteString("tzinfo=datetime.timezone.utc)")
	return b.String()
}

func mapping(items iter.Seq2[string, any]) string {
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for key, value := range items {
		if !first {
			b.WriteString(", ")
		}
		first = false
		b.WriteString(String(key))
		b.WriteString(": ")
		b.WriteString(Value(value))
	}
	b.WriteByte('}')
	return b.String()
}

func reflected(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return "None"
		}
		return Value(v.Elem().Interface())
	case reflect.Bool:
		return boolean(v.Bool())
	case reflect.String:
		return String(v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return Float(v.Float())
	case reflect.Slice, reflect.Array:
		parts := make([]string, v.Len())
		for i := range parts {
			parts[i] = Value(v.Index(i).Interface())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		if v.Type().Key().Kind() == reflect.String {
			return mapping(sortedItems(v))
		}
	}
	return fmt.Sprint(v.Interface())
}

func sortedItems(v reflect.Value) iter.Seq2[string, any] {
	keys := v.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	return func(yield func(string, any) bool) {
		for _, key := range keys {
			if !yield(key.String(), v.MapIndex(key).Interface()) {
				return
			}
		}
	}
}
