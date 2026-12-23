package golden

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"iter"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type sampleError struct{}

func (sampleError) Error() string     { return "bad" }
func (sampleError) ErrorKind() string { return "ValueError" }

type sampleDecimal struct{}

func (sampleDecimal) String() string  { return "1.10" }
func (sampleDecimal) FormatF() string { return "1.10" }

type sampleObject struct{}

func (sampleObject) Items() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) { yield("a", 1) }
}

func TestDiffAcceptsEqualValues(t *testing.T) {
	type row struct {
		Name   string `json:"name"`
		Plain  int
		Hidden int `json:"-"`
	}
	text := "x"
	for want, got := range map[string]any{
		`null`:                             nil,
		`{"a":1}`:                          sampleObject{},
		`{"$dec":"1.10"}`:                  sampleDecimal{},
		`{"$bytes":"AP8="}`:                []byte{0, 0xff},
		`{"$float":"nan"}`:                 math.NaN(),
		`{"$float":"-inf"}`:                math.Inf(-1),
		`{"$time":"2026-12-24T00:00:00Z"}`: time.Date(2026, 12, 24, 3, 0, 0, 0, time.FixedZone("", 3*3600)),
		`{"$text":"7aCA"}`:                 "\xed\xa0\x80",
		`[1,2.0,"é",true]`:                 []any{1, 2.0, "é", true},
		`[]`:                               []string(nil),
		`"x"`:                              &text,
		`{"name":"n","Plain":2}`:           row{Name: "n", Plain: 2, Hidden: 3},
		`{"b":[{"c":null}]}`:               json.RawMessage(`{"b":[{"c":null}]}`),
		`123456789012345678901234567890`:   json.Number("123456789012345678901234567890"),
	} {
		if problem := Diff(json.RawMessage(want), got, CompareOptions{}); problem != "" {
			t.Errorf("%s: %s", want, problem)
		}
	}
}

func TestDiffIsStrictByDefault(t *testing.T) {
	for _, c := range []struct {
		want string
		got  any
		path string
	}{
		{`1`, 1.0, "$: want 1, got 1.0"},
		{`1.0`, 1, "$: want 1.0, got 1"},
		{`0.0`, math.Copysign(0, -1), "$: want 0.0, got -0.0"},
		{`0.1`, math.Nextafter(0.1, 1), "$:"},
		{`"1"`, 1, `$: want "1", got 1`},
		{`{"$dec":"1.1"}`, "1.1", "$: want Decimal(1.1)"},
		{`{"a":null}`, map[string]any{}, "$.a: missing, want null"},
		{`{}`, map[string]any{"a": nil}, "$.a: unexpected null"},
		{`{"a":[1,{"b":2}]}`, map[string]any{"a": []any{1, map[string]int{"b": 3}}}, "$.a[1].b: want 2, got 3"},
		{`[1]`, []int{1, 2}, "$: want 1 items, got 2"},
		{`null`, []any{}, "$: want null"},
		{`1`, func() {}, "golden cannot compare"},
		{`{`, 1, "unreadable expected value"},
	} {
		if problem := Diff(json.RawMessage(c.want), c.got, CompareOptions{}); !strings.HasPrefix(problem, c.path) {
			t.Errorf("%s: %q", c.want, problem)
		}
	}
}

func TestDiffOptions(t *testing.T) {
	near := math.Nextafter(math.Nextafter(0.1, 1), 1)
	if Diff(json.RawMessage(`0.1`), near, CompareOptions{FloatULP: 2}) != "" ||
		Diff(json.RawMessage(`0.1`), near, CompareOptions{FloatULP: 1}) == "" {
		t.Error("FloatULP")
	}
	whole := CompareOptions{IntEqFloat: true}
	if Diff(json.RawMessage(`[1,2.0]`), []any{1.0, 2}, whole) != "" || Diff(json.RawMessage(`1`), 1.5, whole) == "" ||
		Diff(json.RawMessage(`9007199254740993`), 9007199254740992.0, whole) == "" {
		t.Error("IntEqFloat")
	}
	want := json.RawMessage(`{"v":1,"a":{"v":2,"w":3}}`)
	got := map[string]any{"a": map[string]any{"v": 9, "w": 3}}
	if Diff(want, got, CompareOptions{Ignore: []string{"v"}}) != "" ||
		Diff(want, got, CompareOptions{Ignore: []string{"a.v"}}) != "$.v: missing, want 1" {
		t.Error("Ignore")
	}
}

func TestDiffShortensLongReports(t *testing.T) {
	want, err := json.Marshal(make([]int, 50))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(Diff(want, make([]string, 50), CompareOptions{}), "\n"); len(lines) != 21 || lines[20] != "and 30 more" {
		t.Fatal(lines)
	}
}

func TestCheckComparesErrors(t *testing.T) {
	failing := Case{Error: &Failure{Type: "ValueError", Text: "bad"}}
	other := Case{Error: &Failure{Type: "KeyError", Text: "bad"}}
	passing := Case{Out: json.RawMessage("1")}
	if problem := check(failing, nil, sampleError{}, CompareOptions{}); problem != "" {
		t.Error(problem)
	}
	for _, problem := range []string{
		check(other, nil, sampleError{}, CompareOptions{}), check(failing, 1, nil, CompareOptions{}),
		check(failing, nil, errors.New("bad"), CompareOptions{}), check(passing, 1, sampleError{}, CompareOptions{}),
		check(passing, 2, nil, CompareOptions{}),
	} {
		if problem == "" {
			t.Error("a difference passed")
		}
	}
}

func TestRunReadsCompressedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.jsonl.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := gzip.NewWriter(file)
	long := strings.Repeat("x", 3<<20)
	rows := `{"name":"one","fn":"same","args":["a"],"out":"a","error":null}` + "\n" +
		`{"name":"two","fn":"same","args":["` + long + `"],"out":"` + long + `","error":null}`
	if _, err := writer.Write([]byte(rows)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writer.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	ran := 0
	Run(t, path, map[string]func(Case) (any, error){"same": func(c Case) (any, error) {
		ran++
		args, err := Args(c)
		return args[0], err
	}}, CompareOptions{})
	if ran != 2 {
		t.Fatal(ran)
	}
	if _, err := read(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("an absent file must be an error")
	}
	if _, err := Args(Case{Args: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("keyword arguments are not a list")
	}
}
