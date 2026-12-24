package record

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type Style struct {
	SortKeys   bool
	ASCII      bool
	Compact    bool
	Indent     int
	AllowNaN   bool
	DecimalStr bool
}

var (
	CanonicalStyle   = Style{SortKeys: true, Compact: true, DecimalStr: true}
	FingerprintStyle = Style{SortKeys: true, Compact: true, ASCII: true, DecimalStr: true}
	SortedStyle      = Style{SortKeys: true, ASCII: true}
	FileStyle        = Style{Indent: 2}
)

type namedConstant struct {
	word  string
	value any
}

var constants = [...]namedConstant{
	{"null", nil}, {"true", true}, {"false", false},
	{"NaN", math.NaN()}, {"Infinity", math.Inf(1)}, {"-Infinity", math.Inf(-1)},
}

func constant(text string) (namedConstant, bool) {
	for _, c := range constants {
		if strings.HasPrefix(text, c.word) {
			return c, true
		}
	}
	return namedConstant{}, false
}

func Dumps(v any, s Style) ([]byte, error) {
	e := encoder{style: s, comma: ", ", colon: ": "}
	if s.Compact {
		e.comma, e.colon = ",", ":"
	}
	if s.Indent > 0 {
		e.comma = ","
	}
	if err := e.write(v, 0); err != nil {
		return nil, err
	}
	if e.broken {
		return nil, encodingError(string(e.out))
	}
	return e.out, nil
}

func Canonical(v any) (string, error) {
	out, err := Dumps(v, CanonicalStyle)
	return string(out), err
}

func SHA256(v any) (string, error) {
	switch x := v.(type) {
	case []byte:
		return SHA256Bytes(x), nil
	case string:
		if !utf8.ValidString(x) {
			return "", encodingError(x)
		}
		return SHA256Bytes([]byte(x)), nil
	}
	out, err := Dumps(v, CanonicalStyle)
	if err != nil {
		return "", err
	}
	return SHA256Bytes(out), nil
}

func SHA256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func FloatRepr(f float64) string {
	return pyrepr.Float(f)
}

func encodingError(text string) error {
	position, first, count := 0, "", 0
	for i := 0; i < len(text); position++ {
		r, size := pyrepr.DecodeRune(text[i:])
		surrogate := r >= 0xd800 && r <= 0xdfff
		if r == utf8.RuneError && size == 1 {
			r, surrogate = 0xdc00|rune(text[i]), true
		}
		if !surrogate && count > 0 {
			break
		}
		if surrogate {
			if count == 0 {
				first = fmt.Sprintf(`\u%04x`, r)
			}
			count++
		}
		i += size
	}
	where := fmt.Sprintf("character '%s' in position %d", first, position-1)
	if count > 1 {
		where = fmt.Sprintf("characters in position %d-%d", position-count, position-1)
	}
	return fault.Wrap(fault.UnicodeEncodeError, nil,
		"'utf-8' codec can't encode %s: surrogates not allowed", where)
}

type encoder struct {
	style  Style
	comma  string
	colon  string
	out    []byte
	broken bool
}

func (e *encoder) write(v any, depth int) error {
	v, err := normalize(v)
	if err != nil {
		return err
	}
	switch x := v.(type) {
	case nil:
		e.out = append(e.out, "null"...)
	case bool:
		if x {
			e.out = append(e.out, "true"...)
		} else {
			e.out = append(e.out, "false"...)
		}
	case string:
		e.text(x)
	case json.Number:
		e.out = append(e.out, x...)
	case float64:
		return e.float(x)
	case pydec.Dec:
		if !e.style.DecimalStr {
			return notSerializable("Decimal")
		}
		e.text(x.String())
	case time.Time:
		if !e.style.DecimalStr {
			return notSerializable("datetime")
		}
		e.text(pytime.ISO(x))
	case []any:
		return e.array(x, depth)
	case Record:
		if !e.style.SortKeys {
			return fault.Type("a plain map has no key order; use record.Object or a style with SortKeys")
		}
		fields := make(Object, 0, len(x))
		for key, value := range x {
			fields = append(fields, Field{Key: key, Value: value})
		}
		return e.object(fields, depth)
	case Object:
		if e.style.SortKeys {
			x = slices.Clone(x)
		}
		return e.object(x, depth)
	}
	return nil
}

func (e *encoder) float(f float64) error {
	word := ""
	switch {
	case math.IsNaN(f):
		word = "NaN"
	case math.IsInf(f, 1):
		word = "Infinity"
	case math.IsInf(f, -1):
		word = "-Infinity"
	}
	if word == "" {
		word = pyrepr.Float(f)
	} else if !e.style.AllowNaN {
		return fault.Value("Out of range float values are not JSON compliant: %s", pyrepr.Float(f))
	}
	e.out = append(e.out, word...)
	return nil
}

func (e *encoder) line(depth int) {
	if e.style.Indent > 0 {
		e.out = append(e.out, '\n')
		e.out = append(e.out, strings.Repeat(" ", e.style.Indent*depth)...)
	}
}

func (e *encoder) array(values []any, depth int) error {
	if len(values) == 0 {
		e.out = append(e.out, "[]"...)
		return nil
	}
	e.out = append(e.out, '[')
	for i, value := range values {
		if i > 0 {
			e.out = append(e.out, e.comma...)
		}
		e.line(depth + 1)
		if err := e.write(value, depth+1); err != nil {
			return err
		}
	}
	e.line(depth)
	e.out = append(e.out, ']')
	return nil
}

func (e *encoder) object(fields Object, depth int) error {
	if len(fields) == 0 {
		e.out = append(e.out, "{}"...)
		return nil
	}
	if e.style.SortKeys {
		slices.SortStableFunc(fields, func(a, b Field) int { return strings.Compare(a.Key, b.Key) })
	}
	e.out = append(e.out, '{')
	for i, field := range fields {
		if i > 0 {
			e.out = append(e.out, e.comma...)
		}
		e.line(depth + 1)
		e.text(field.Key)
		e.out = append(e.out, e.colon...)
		if err := e.write(field.Value, depth+1); err != nil {
			return err
		}
	}
	e.line(depth)
	e.out = append(e.out, '}')
	return nil
}

func (e *encoder) text(s string) {
	e.out = append(e.out, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			i++
			e.ascii(c)
			continue
		}
		r, size := pyrepr.DecodeRune(s[i:])
		invalid := r == utf8.RuneError && size == 1
		surrogate := r >= 0xd800 && r <= 0xdfff
		e.broken = e.broken || invalid || surrogate && !e.style.ASCII
		switch {
		case !e.style.ASCII || invalid:
			e.out = append(e.out, s[i:i+size]...)
		case r > 0xffff:
			r -= 0x10000
			e.out = fmt.Appendf(e.out, `\u%04x\u%04x`, 0xd800|r>>10, 0xdc00|r&0x3ff)
		default:
			e.out = fmt.Appendf(e.out, `\u%04x`, r)
		}
		i += size
	}
	e.out = append(e.out, '"')
}

func (e *encoder) ascii(c byte) {
	switch c {
	case '"', '\\':
		e.out = append(e.out, '\\', c)
	case '\n':
		e.out = append(e.out, `\n`...)
	case '\r':
		e.out = append(e.out, `\r`...)
	case '\t':
		e.out = append(e.out, `\t`...)
	case '\b':
		e.out = append(e.out, `\b`...)
	case '\f':
		e.out = append(e.out, `\f`...)
	default:
		if c < 0x20 || c == 0x7f && e.style.ASCII {
			e.out = fmt.Appendf(e.out, `\u%04x`, c)
			return
		}
		e.out = append(e.out, c)
	}
}
