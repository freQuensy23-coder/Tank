package toolargs

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const exponentFrom = 1e21

func Read(raw []byte) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return record.Object{}, nil
	}
	value, err := record.DecodeOrdered(raw)
	if err != nil {
		if value, err = record.DecodeOrdered([]byte(repaired(string(raw)))); err != nil {
			return nil, err
		}
	}
	return wire(value), nil
}

func wire(value any) any {
	switch x := value.(type) {
	case record.Object:
		for i := range x {
			x[i].Value = wire(x[i].Value)
		}
	case []any:
		for i := range x {
			x[i] = wire(x[i])
		}
	case json.Number:
		number, _ := strconv.ParseFloat(x.String(), 64)
		return double(number)
	case float64:
		return double(x)
	}
	return value
}

func double(number float64) any {
	switch {
	case math.IsInf(number, 0), math.IsNaN(number):
		return nil
	case number == 0:
		return json.Number("0")
	case number == math.Trunc(number) && math.Abs(number) < exponentFrom:
		return json.Number(strconv.FormatFloat(number, 'f', -1, 64))
	}
	return number
}

func repaired(text string) string {
	var out strings.Builder
	quoted := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case !quoted || c == '"':
			if c == '"' {
				quoted = !quoted
			}
			out.WriteByte(c)
		case c == '\\':
			size := escapeSize(text[i:])
			if size == 0 {
				out.WriteString(`\\`)
				continue
			}
			out.WriteString(text[i : i+size])
			i += size - 1
		case c < ' ':
			out.WriteString(`\u00`)
			out.WriteByte("01"[c>>4])
			out.WriteByte("0123456789abcdef"[c&15])
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}

func escapeSize(text string) int {
	if len(text) < 2 || strings.IndexByte(`"\/bfnrtu`, text[1]) < 0 {
		return 0
	}
	if text[1] != 'u' {
		return 2
	}
	if len(text) < 6 || run(text[2:6], isHex) != 4 {
		return 0
	}
	return 6
}
