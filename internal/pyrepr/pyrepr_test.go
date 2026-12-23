package pyrepr_test

import (
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type goldenFns = map[string]func(golden.Case) (any, error)

func withArgs(fn func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return fn(args)
	}
}

func TestParity_repr(t *testing.T) {
	golden.Run(t, "testdata/golden/repr.jsonl.gz", goldenFns{
		"python_repr": withArgs(func(args []any) (any, error) {
			if text, ok := args[0].(golden.Decimal); ok {
				return pyrepr.Value(pydec.MustParse(string(text))), nil
			}
			return pyrepr.Value(args[0]), nil
		}),
		"json_repr": withArgs(func(args []any) (any, error) {
			v, err := record.DecodeOrdered([]byte(args[0].(string)))
			return pyrepr.Value(v), err
		}),
		"sorted_repr": withArgs(func(args []any) (any, error) {
			v, err := record.Decode([]byte(args[0].(string)))
			return pyrepr.Value(v), err
		}),
	}, golden.CompareOptions{})
}

func TestParity_float_repr(t *testing.T) {
	golden.Run(t, "testdata/golden/floats.jsonl.gz", goldenFns{
		"float_reprs": withArgs(func(args []any) (any, error) {
			var out []string
			for _, f := range args[0].([]any) {
				out = append(out, pyrepr.Float(f.(float64)))
			}
			return out, nil
		}),
	}, golden.CompareOptions{})
}

func TestParity_isprintable(t *testing.T) {
	golden.Run(t, "testdata/golden/printable.jsonl.gz", goldenFns{
		"printable_ranges": func(golden.Case) (any, error) {
			var ranges [][2]rune
			for r := rune(0); r <= 0x10ffff; r++ {
				if !pyrepr.IsPrintable(r) {
					continue
				}
				if last := len(ranges) - 1; last >= 0 && ranges[last][1] == r-1 {
					ranges[last][1] = r
				} else {
					ranges = append(ranges, [2]rune{r, r})
				}
			}
			return ranges, nil
		},
	}, golden.CompareOptions{})
}

func TestReprOfGoTypes(t *testing.T) {
	type label string
	text := "x"
	var absent *string
	for want, v := range map[string]any{
		"'START'":       label("START"),
		"'x'":           &text,
		"None":          absent,
		"['a', \"b'\"]": []string{"a", "b'"},
		"7":             uint8(7),
		"-7":            int32(-7),
		"[1, 2]":        [2]int{1, 2},
		"{'a': 1}":      map[string]int{"a": 1},
		"True":          json.RawMessage(nil) == nil,
		"0":             json.Number("-0"),
		"1.5":           json.Number("1.50"),
	} {
		if got := pyrepr.Value(v); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := pyrepr.String("a\xffb"); got != `'a\udcffb'` {
		t.Errorf("invalid byte prints as %s", got)
	}
}
