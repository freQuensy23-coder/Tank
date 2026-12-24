package tokensheet

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	vectors = "testdata/golden/"
	token   = "uniswap:UNI"
)

type edit struct {
	start, end int
	text       string
}

func (e *edit) UnmarshalJSON(raw []byte) error {
	return json.Unmarshal(raw, &[]any{&e.start, &e.end, &e.text})
}

func documents(t testing.TB) map[string]string {
	t.Helper()
	found := map[string]string{}
	for _, c := range golden.Load(t, vectors+"documents.jsonl.gz") {
		var text string
		if err := json.Unmarshal(c.Out, &text); err != nil {
			t.Fatal(err)
		}
		found[c.Name] = text
	}
	if len(found) != 22 {
		t.Fatalf("%d documents", len(found))
	}
	return found
}

func arguments(c golden.Case, targets ...any) error {
	return json.Unmarshal(c.Args, &targets)
}

func pairs(rows []row) [][]string {
	shown := make([][]string, len(rows))
	for i, line := range rows {
		shown[i] = []string{line.marker, line.text}
	}
	return shown
}

func TestParity_edits_of_the_real_sheets(t *testing.T) {
	sheets := documents(t)
	change := func(c golden.Case) (symbol, before, after string, err error) {
		var edits []edit
		if err := arguments(c, &symbol, &edits); err != nil {
			return "", "", "", err
		}
		before = sheets[symbol]
		text := []rune(before)
		slices.SortFunc(edits, func(a, b edit) int { return b.start - a.start })
		for _, e := range edits {
			text = slices.Concat(text[:e.start], []rune(e.text), text[e.end:])
		}
		return symbol, before, string(text), nil
	}
	golden.Run(t, vectors+"edits.jsonl.gz", map[string]func(golden.Case) (any, error){
		"document_headings": func(c golden.Case) (any, error) {
			var symbol string
			err := arguments(c, &symbol)
			return headings(sheets[symbol]), err
		},
		"document_edit": func(c golden.Case) (any, error) {
			_, before, after, err := change(c)
			if err != nil {
				return nil, err
			}
			return true, checkAutomaticEdit(before, after)
		},
		"document_rows": func(c golden.Case) (any, error) {
			symbol, before, after, err := change(c)
			return pairs(diffRows(symbol, before, after)), err
		},
		"document_fits": func(c golden.Case) (any, error) {
			symbol, before, after, err := change(c)
			if err != nil {
				return nil, err
			}
			return true, checkDiffFits(symbol, before, after)
		},
	}, golden.CompareOptions{})
}

func TestParity_texts(t *testing.T) {
	two := func(use func(before, after string) (any, error)) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			var before, after string
			if err := arguments(c, &before, &after); err != nil {
				return nil, err
			}
			return use(before, after)
		}
	}
	three := func(use func(name, before, after string) any) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			var name, before, after string
			err := arguments(c, &name, &before, &after)
			return use(name, before, after), err
		}
	}
	golden.Run(t, vectors+"texts.jsonl.gz", map[string]func(golden.Case) (any, error){
		"headings": func(c golden.Case) (any, error) {
			var text string
			err := arguments(c, &text)
			return headings(text), err
		},
		"reason_sentence": func(c golden.Case) (any, error) {
			var text string
			if err := arguments(c, &text); err != nil {
				return nil, err
			}
			return reasonSentence(text)
		},
		"repeated": func(c golden.Case) (any, error) {
			var text string
			var count int
			if err := arguments(c, &text, &count); err != nil {
				return nil, err
			}
			return true, checkMarkdown(strings.Repeat(text, count))
		},
		"diff_rows": three(func(name, before, after string) any { return pairs(diffRows(name, before, after)) }),
		"diff_svg":  three(func(name, before, after string) any { return diffSVG(name, before, after) }),
		"text_edit": two(func(before, after string) (any, error) { return true, checkAutomaticEdit(before, after) }),
		"fits":      two(func(before, after string) (any, error) { return true, checkDiffFits(token, before, after) }),
	}, golden.CompareOptions{})
}

func shownText(rows []row, marker string) string {
	text := ""
	for _, line := range rows {
		switch {
		case line.marker != marker:
		case strings.HasPrefix(line.text, "  ") && text != "":
			text += line.text[2:]
		default:
			text += line.text[1:]
		}
	}
	return text
}

func TestPort_test_diff_image_shows_the_whole_change_of_a_long_real_paragraph(t *testing.T) {
	before := documents(t)["UNI"]
	paragraph := slices.MaxFunc(pytext.SplitLines(before), func(a, b string) int { return pytext.Len(a) - pytext.Len(b) })
	if pytext.Len(paragraph) <= 1000 {
		t.Fatal("the paragraph is short")
	}
	changed := pytext.Slice(paragraph, 0, 500) + "REPLACED" + pytext.Slice(paragraph, 508, pytext.Len(paragraph))
	after := strings.ReplaceAll(before, paragraph, changed)
	rows := diffRows(token, before, after)
	if shownText(rows, "-") != paragraph || shownText(rows, "+") != changed || len(rows) >= diffMaxRows {
		t.Fatalf("%v", rows)
	}
	svg := diffSVG(token, before, after)
	if strings.Count(svg, "<text") != len(rows)+2 || strings.Contains(svg, "…") {
		t.Fatal(svg)
	}
}

func TestPort_test_diff_image_does_not_drop_lines_of_a_long_change(t *testing.T) {
	before := documents(t)["UNI"]
	after := before
	for i := range 82 {
		after += "\r\nAppended fact " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ": " + strings.Repeat("detail ", 30)
	}
	rows := diffRows(token, before, after)
	added := 0
	for _, line := range rows {
		if line.marker == "+" {
			added++
		}
	}
	if added < 82 || !strings.Contains(shownText(rows, "+"), "Appended fact 81:") {
		t.Fatalf("%d lines", added)
	}
}

func TestBytesThatAreNotUTF8AreRefused(t *testing.T) {
	if err := checkMarkdown("a\xff"); err == nil || err.Error() != "Token context must be UTF-8 Markdown under 180 KB" {
		t.Fatal(err)
	}
}
