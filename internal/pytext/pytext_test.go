package pytext_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type goldenFns = map[string]func(golden.Case) (any, error)

func withArgs(fn func(args []any) any) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return fn(args), nil
	}
}

func onText(fn func(s string) any) func(golden.Case) (any, error) {
	return withArgs(func(args []any) any { return fn(args[0].(string)) })
}

func integer(v any) int {
	n, err := v.(json.Number).Int64()
	if err != nil {
		panic(err)
	}
	return int(n)
}

func lines(v any) []string {
	var out []string
	for _, item := range v.([]any) {
		out = append(out, item.(string))
	}
	return out
}

func ranges(test func(r rune) bool) [][2]rune {
	out := [][2]rune{}
	for r := rune(0); r <= 0x10ffff; r++ {
		if r >= 0xd800 && r <= 0xdfff || !test(r) {
			continue
		}
		if last := len(out) - 1; last >= 0 && out[last][1] == r-1 {
			out[last][1] = r
		} else {
			out = append(out, [2]rune{r, r})
		}
	}
	return out
}

func constantly(v func() any) func(golden.Case) (any, error) {
	return func(golden.Case) (any, error) { return v(), nil }
}

func TestParity_unicode_tables(t *testing.T) {
	golden.Run(t, "testdata/golden/unicode.jsonl.gz", goldenFns{
		"space_ranges": constantly(func() any { return ranges(pytext.IsSpace) }),
		"word_ranges":  constantly(func() any { return ranges(pytext.IsWord) }),
		"sigma_context": withArgs(func(args []any) any {
			rows := []any{}
			for r := rune(integer(args[0])); r < rune(integer(args[1])); r++ {
				if r >= 0xd800 && r <= 0xdfff {
					continue
				}
				c := string(r)
				row := [4]bool{
					endsInFinalSigma(c + "Σ"), endsInFinalSigma("A" + c + "Σ"),
					strings.HasPrefix(pytext.Lower("AΣ"+c), "aς"), strings.HasPrefix(pytext.Lower("AΣ"+c+"A"), "aς"),
				}
				if row != [4]bool{false, false, true, true} {
					rows = append(rows, []any{int(r), row[0], row[1], row[2], row[3]})
				}
			}
			return rows
		}),
		"case_mappings": withArgs(func(args []any) any {
			rows := []any{}
			for r := rune(integer(args[0])); r < rune(integer(args[1])); r++ {
				if r >= 0xd800 && r <= 0xdfff {
					continue
				}
				s := string(r)
				row := []any{int(r), pytext.Lower(s), pytext.Upper(s), pytext.Capitalize(s), pytext.CaseFold(s)}
				if slices.ContainsFunc(row[1:], func(v any) bool { return v != s }) {
					rows = append(rows, row)
				}
			}
			return rows
		}),
	}, golden.CompareOptions{})
}

func endsInFinalSigma(s string) bool {
	return strings.HasSuffix(pytext.Lower(s), "ς")
}

func TestParity_text(t *testing.T) {
	golden.Run(t, "testdata/golden/text.jsonl.gz", goldenFns{
		"strip": onText(func(s string) any {
			return []string{pytext.Strip(s), pytext.LStrip(s), pytext.RStrip(s)}
		}),
		"split": onText(func(s string) any {
			return []any{pytext.Fields(s), pytext.SplitLines(s), pytext.CollapseSpace(s)}
		}),
		"cases_of": onText(func(s string) any {
			return []string{pytext.Lower(s), pytext.Upper(s), pytext.Capitalize(s), pytext.CaseFold(s)}
		}),
		"length": onText(func(s string) any { return []int{pytext.Len(s), pytext.UTF16Len(s)} }),
		"escape": onText(func(s string) any { return pytext.EscapeHTML(s) }),
		"strip_chars": withArgs(func(args []any) any {
			return pytext.StripChars(args[0].(string), args[1].(string))
		}),
		"cut": withArgs(func(args []any) any {
			return pytext.Slice(args[0].(string), integer(args[1]), integer(args[2]))
		}),
		"utf16_prefix": withArgs(func(args []any) any {
			return pytext.UTF16Prefix(args[0].(string), integer(args[1]))
		}),
		"clip_utf16": withArgs(func(args []any) any {
			return pytext.ClipUTF16(args[0].(string), integer(args[1]))
		}),
	}, golden.CompareOptions{})
}

func TestParity_html_unescape(t *testing.T) {
	golden.Run(t, "testdata/golden/unescape.jsonl.gz", goldenFns{
		"unescape": onText(func(s string) any { return pytext.UnescapeHTML(s) }),
	}, golden.CompareOptions{})
}

func TestParity_difflib(t *testing.T) {
	golden.Run(t, "testdata/golden/difflib.jsonl.gz", goldenFns{
		"ratio": withArgs(func(args []any) any { return pytext.Ratio(args[0].(string), args[1].(string)) }),
		"opcodes": withArgs(func(args []any) any {
			rows := []any{}
			for _, code := range pytext.Opcodes(lines(args[0]), lines(args[1])) {
				rows = append(rows, []any{code.Tag, code.I1, code.I2, code.J1, code.J2})
			}
			return rows
		}),
		"unified": withArgs(func(args []any) any {
			return pytext.UnifiedDiff(lines(args[0]), lines(args[1]), "a/T.md", "b/T.md", integer(args[2]))
		}),
	}, golden.CompareOptions{})
}

func TestWordBoundaryIsUnicodeAware(t *testing.T) {
	s := "né, Ωx"
	want := map[int]bool{0: true, 1: false, 3: true, 4: false, 5: true, 7: false, len(s): true, -1: false, 99: false}
	for at, boundary := range want {
		if pytext.IsWordBoundary(s, at) != boundary {
			t.Errorf("at %d", at)
		}
	}
	if pytext.IsWordBoundary("", 0) {
		t.Error("empty text")
	}
}

func TestReprPrintsDocuments(t *testing.T) {
	got := pytext.Repr(map[string]any{"b": []any{nil, true, 1.0}, "a": pydec.MustParse("1.10")})
	if got != "{'a': Decimal('1.10'), 'b': [None, True, 1.0]}" {
		t.Fatal(got)
	}
}
