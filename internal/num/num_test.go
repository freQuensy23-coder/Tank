package num_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

type goldenFns = map[string]func(golden.Case) (any, error)

func withArgs(fn func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		for i := range args {
			if text, ok := args[i].(golden.Decimal); ok {
				args[i] = pydec.MustParse(string(text))
			}
		}
		return fn(args)
	}
}

func binary(op func(a, b num.Dec) num.Dec) func(golden.Case) (any, error) {
	return withArgs(func(args []any) (any, error) { return op(args[0].(num.Dec), args[1].(num.Dec)), nil })
}

func decimals(v any) []num.Dec {
	var out []num.Dec
	for _, item := range v.([]any) {
		out = append(out, pydec.MustParse(string(item.(golden.Decimal))))
	}
	return out
}

func TestParity_decimal_arithmetic(t *testing.T) {
	golden.Run(t, "testdata/golden/arithmetic.jsonl.gz", goldenFns{
		"decimal_of": withArgs(func(args []any) (any, error) { return num.FromAny(args[0]) }),
		"add":        binary(num.Add),
		"subtract":   binary(num.Sub),
		"multiply":   binary(num.Mul),
		"quotient": withArgs(func(args []any) (any, error) {
			return num.Div(args[0].(num.Dec), args[1].(num.Dec))
		}),
		"total":        withArgs(func(args []any) (any, error) { return num.Sum(decimals(args[0])), nil }),
		"decimal_mean": withArgs(func(args []any) (any, error) { return num.Mean(decimals(args[0])) }),
		"float_mean": withArgs(func(args []any) (any, error) {
			var values []float64
			for _, item := range args[0].([]any) {
				values = append(values, item.(float64))
			}
			return num.FloatMean(values)
		}),
		"to_float": withArgs(func(args []any) (any, error) { return num.Float(args[0].(num.Dec)), nil }),
	}, golden.CompareOptions{})
}

func TestParity_format(t *testing.T) {
	golden.Run(t, "testdata/golden/format.jsonl.gz", goldenFns{
		"format_decimal": withArgs(func(args []any) (any, error) {
			return num.Format(args[0].(num.Dec), args[1].(string))
		}),
		"format_float": withArgs(func(args []any) (any, error) {
			return num.FormatFloat(args[0].(float64), args[1].(string))
		}),
	}, golden.CompareOptions{})
}

func TestParity_round(t *testing.T) {
	golden.Run(t, "testdata/golden/round.jsonl.gz", goldenFns{
		"round_float": withArgs(func(args []any) (any, error) {
			digits, err := args[1].(json.Number).Int64()
			return num.RoundHalfEven(args[0].(float64), int(digits)), err
		}),
	}, golden.CompareOptions{})
}

func TestFromFloatUsesTheShortestText(t *testing.T) {
	d, err := num.FromFloat(0.1)
	if err != nil || d.String() != "0.1" {
		t.Fatal(d, err)
	}
	for _, f := range []float64{math.NaN(), math.Inf(1)} {
		if _, err := num.FromFloat(f); fault.KindOf(err) != "InvalidOperation" {
			t.Fatal(err)
		}
	}
}

func TestUnknownFormatIsRefused(t *testing.T) {
	for _, spec := range []string{"", "x", ".f", "10.2f", ".2", ".99999999999999999999f"} {
		if text, err := num.FormatFloat(1, spec); !fault.IsRefusal(err) {
			t.Errorf("%q gave %q", spec, text)
		}
		if text, err := num.Format(pydec.FromInt(1), spec); !fault.IsRefusal(err) {
			t.Errorf("%q gave %q", spec, text)
		}
	}
}
