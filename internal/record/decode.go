package record

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

const (
	maxNesting   = 9998
	maxIntDigits = 4300
)

func Decode(data []byte) (any, error) {
	return decode(data, false)
}

func DecodeOrdered(data []byte) (any, error) {
	return decode(data, true)
}

func DecodeRecord(data []byte) (Record, error) {
	v, err := Decode(data)
	if err != nil {
		return nil, err
	}
	r, ok := v.(Record)
	if !ok {
		return nil, fault.Value("JSON document is not an object")
	}
	return r, nil
}

func decode(data []byte, ordered bool) (any, error) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if err := checkEncoding(data); err != nil {
		return nil, err
	}
	d := decoder{text: string(data), ordered: ordered}
	d.skipSpace()
	v, err := d.value(0)
	if err != nil {
		return nil, err
	}
	d.skipSpace()
	if d.pos != len(d.text) {
		return nil, d.fail("Extra data", d.pos)
	}
	return v, nil
}

func checkEncoding(data []byte) error {
	if utf8.Valid(data) {
		return nil
	}
	text := string(data)
	for i := 0; i < len(text); {
		r, size := pyrepr.DecodeRune(text[i:])
		if r != utf8.RuneError || size != 1 {
			i += size
			continue
		}
		span, reason := brokenSequence(text[i:])
		where := fmt.Sprintf("byte 0x%02x in position %d", text[i], i)
		if span > 1 {
			where = fmt.Sprintf("bytes in position %d-%d", i, i+span-1)
		}
		return fault.Wrap(fault.UnicodeDecodeError, nil, "'utf-8' codec can't decode %s: %s", where, reason)
	}
	return nil
}

func brokenSequence(s string) (span int, reason string) {
	first := s[0]
	if first < 0xc2 || first > 0xf4 {
		return 1, "invalid start byte"
	}
	length, low, high := 2, byte(0x80), byte(0xbf)
	switch {
	case first >= 0xf0:
		length = 4
	case first >= 0xe0:
		length = 3
	}
	switch first {
	case 0xe0:
		low = 0xa0
	case 0xed:
		high = 0x9f
	case 0xf0:
		low = 0x90
	case 0xf4:
		high = 0x8f
	}
	for span = 1; span < length; span++ {
		if span == len(s) {
			return span, "unexpected end of data"
		}
		if s[span] < low || s[span] > high {
			break
		}
		low, high = 0x80, 0xbf
	}
	return span, "invalid continuation byte"
}

type decoder struct {
	text    string
	pos     int
	ordered bool
}

func (d *decoder) fail(message string, at int) error {
	before := d.text[:at]
	line := strings.Count(before, "\n") + 1
	column := runeCount(before[strings.LastIndexByte(before, '\n')+1:]) + 1
	return fault.Wrap(fault.JSONDecodeError, nil, "%s: line %d column %d (char %d)",
		message, line, column, runeCount(before))
}

func runeCount(s string) int {
	count := 0
	for i := 0; i < len(s); count++ {
		_, size := pyrepr.DecodeRune(s[i:])
		i += size
	}
	return count
}

func (d *decoder) skipSpace() {
	for d.pos < len(d.text) {
		switch d.text[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

func (d *decoder) peek() byte {
	if d.pos < len(d.text) {
		return d.text[d.pos]
	}
	return 0
}

func (d *decoder) value(depth int) (any, error) {
	switch c := d.peek(); {
	case c == '"':
		return d.str()
	case c == '{':
		if depth >= maxNesting {
			return nil, tooDeep("object")
		}
		return d.object(depth + 1)
	case c == '[':
		if depth >= maxNesting {
			return nil, tooDeep("array")
		}
		return d.array(depth + 1)
	case c == '-' || c >= '0' && c <= '9':
		return d.number()
	}
	if v, ok := constant(d.text[d.pos:]); ok {
		d.pos += len(v.word)
		return v.value, nil
	}
	return nil, d.fail("Expecting value", d.pos)
}

func tooDeep(container string) error {
	return fault.Wrap(fault.RecursionError, nil,
		"maximum recursion depth exceeded while decoding a JSON %s from a unicode string", container)
}

func (d *decoder) object(depth int) (any, error) {
	var fields Object
	index := map[string]int{}
	if !d.ordered {
		index = nil
	}
	plain := Record{}
	d.pos++
	d.skipSpace()
	if d.peek() == '}' {
		d.pos++
		if d.ordered {
			return Object{}, nil
		}
		return plain, nil
	}
	for {
		if d.peek() != '"' {
			return nil, d.fail("Expecting property name enclosed in double quotes", d.pos)
		}
		key, err := d.str()
		if err != nil {
			return nil, err
		}
		d.skipSpace()
		if d.peek() != ':' {
			return nil, d.fail("Expecting ':' delimiter", d.pos)
		}
		d.pos++
		d.skipSpace()
		value, err := d.value(depth)
		if err != nil {
			return nil, err
		}
		if !d.ordered {
			plain[key] = value
		} else if at, seen := index[key]; seen {
			fields[at].Value = value
		} else {
			index[key] = len(fields)
			fields = append(fields, Field{Key: key, Value: value})
		}
		done, err := d.next('}', "object")
		if err != nil {
			return nil, err
		}
		if done && d.ordered {
			return fields, nil
		}
		if done {
			return plain, nil
		}
	}
}

func (d *decoder) array(depth int) (any, error) {
	values := []any{}
	d.pos++
	d.skipSpace()
	if d.peek() == ']' {
		d.pos++
		return values, nil
	}
	for {
		value, err := d.value(depth)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		done, err := d.next(']', "array")
		if err != nil {
			return nil, err
		}
		if done {
			return values, nil
		}
	}
}

func (d *decoder) next(end byte, container string) (done bool, err error) {
	d.skipSpace()
	switch d.peek() {
	case end:
		d.pos++
		return true, nil
	case ',':
	default:
		return false, d.fail("Expecting ',' delimiter", d.pos)
	}
	comma := d.pos
	d.pos++
	d.skipSpace()
	if d.peek() == end {
		return false, d.fail("Illegal trailing comma before end of "+container, comma)
	}
	return false, nil
}

func (d *decoder) str() (string, error) {
	begin := d.pos
	d.pos++
	start := d.pos
	var b strings.Builder
	for d.pos < len(d.text) {
		c := d.text[d.pos]
		switch {
		case c == '"':
			tail := d.text[start:d.pos]
			d.pos++
			if b.Len() == 0 {
				return tail, nil
			}
			b.WriteString(tail)
			return b.String(), nil
		case c < 0x20:
			return "", d.fail("Invalid control character at", d.pos)
		case c == '\\':
			b.WriteString(d.text[start:d.pos])
			if d.pos+1 >= len(d.text) {
				return "", d.fail("Unterminated string starting at", begin)
			}
			if err := d.escape(&b); err != nil {
				return "", err
			}
			start = d.pos
		default:
			d.pos++
		}
	}
	return "", d.fail("Unterminated string starting at", begin)
}

func (d *decoder) escape(b *strings.Builder) error {
	c := d.text[d.pos+1]
	if c == 'u' {
		return d.unicodeEscape(b)
	}
	at := strings.IndexByte(`"\/bfnrt`, c)
	if at < 0 {
		return d.fail(`Invalid \escape`, d.pos)
	}
	b.WriteByte("\"\\/\b\f\n\r\t"[at])
	d.pos += 2
	return nil
}

func (d *decoder) unicodeEscape(b *strings.Builder) error {
	r, ok := hexRune(d.text, d.pos+2)
	if !ok {
		return d.fail(`Invalid \uXXXX escape`, d.pos+1)
	}
	d.pos += 6
	if r >= 0xd800 && r <= 0xdbff && strings.HasPrefix(d.text[d.pos:], `\u`) {
		low, ok := hexRune(d.text, d.pos+2)
		if !ok {
			return d.fail(`Invalid \uXXXX escape`, d.pos+1)
		}
		if low >= 0xdc00 && low <= 0xdfff {
			r = 0x10000 + (r-0xd800)<<10 + (low - 0xdc00)
			d.pos += 6
		}
	}
	if r >= 0xd800 && r <= 0xdfff {
		b.Write([]byte{0xe0 | byte(r>>12), 0x80 | byte(r>>6)&0x3f, 0x80 | byte(r)&0x3f})
		return nil
	}
	b.WriteRune(r)
	return nil
}

func hexRune(s string, at int) (rune, bool) {
	if at+4 > len(s) || strings.Trim(s[at:at+4], "0123456789abcdefABCDEF") != "" {
		return 0, false
	}
	value, err := strconv.ParseUint(s[at:at+4], 16, 32)
	return rune(value), err == nil
}

func (d *decoder) number() (any, error) {
	rest := d.text[d.pos:]
	if strings.HasPrefix(rest, "-Infinity") {
		v, _ := constant(rest)
		d.pos += len(v.word)
		return v.value, nil
	}
	end := 0
	if rest[0] == '-' {
		end = 1
	}
	whole := digitsAt(rest, end)
	if whole == 0 {
		return nil, d.fail("Expecting value", d.pos)
	}
	if rest[end] == '0' {
		whole = 1
	}
	end += whole
	isFloat := false
	if end < len(rest) && rest[end] == '.' {
		if fraction := digitsAt(rest, end+1); fraction > 0 {
			end += 1 + fraction
			isFloat = true
		}
	}
	if end < len(rest) && (rest[end] == 'e' || rest[end] == 'E') {
		at := end + 1
		if at < len(rest) && (rest[at] == '+' || rest[at] == '-') {
			at++
		}
		if exponent := digitsAt(rest, at); exponent > 0 {
			end = at + exponent
			isFloat = true
		}
	}
	d.pos += end
	if isFloat {
		f, _ := strconv.ParseFloat(rest[:end], 64)
		return f, nil
	}
	if whole > maxIntDigits {
		return nil, fault.Value("Exceeds the limit (%d digits) for integer string conversion: value has %d digits; "+
			"use sys.set_int_max_str_digits() to increase the limit", maxIntDigits, whole)
	}
	return normalizeNumber(json.Number(rest[:end]))
}

func digitsAt(s string, at int) int {
	end := at
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return max(end-at, 0)
}
