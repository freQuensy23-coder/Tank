package golden

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
)

type Case struct {
	Name  string          `json:"name"`
	Fn    string          `json:"fn"`
	Args  json.RawMessage `json:"args"`
	Out   json.RawMessage `json:"out"`
	Error *Failure        `json:"error"`
}

type Failure struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type kinded interface {
	error
	ErrorKind() string
}

const readBuffer = 1 << 20

func Load(t testing.TB, path string) []Case {
	t.Helper()
	cases, err := read(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if len(cases) == 0 {
		t.Fatalf("%s: no cases", path)
	}
	return cases
}

func read(path string) (cases []Case, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	reader := bufio.NewReaderSize(unzipped, readBuffer)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 1 {
			var c Case
			if err := json.Unmarshal(line, &c); err != nil {
				return nil, err
			}
			cases = append(cases, c)
		}
		if errors.Is(readErr, io.EOF) {
			return cases, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}

func Run(t *testing.T, path string, fns map[string]func(c Case) (any, error), o CompareOptions) {
	t.Helper()
	for _, c := range Load(t, path) {
		t.Run(c.Name, func(t *testing.T) {
			fn, ok := fns[c.Fn]
			if !ok {
				t.Fatalf("no Go function for %s", c.Fn)
			}
			got, err := fn(c)
			if problem := check(c, got, err, o); problem != "" {
				t.Errorf("%s(%s)\n%s", c.Fn, abbreviate(c.Args), problem)
			}
		})
	}
}

func check(c Case, got any, err error, o CompareOptions) string {
	if c.Error == nil {
		if err != nil {
			return "unexpected error " + describe(err) + ", want " + abbreviate(c.Out)
		}
		return Diff(c.Out, got, o)
	}
	want := c.Error.Type + ": " + c.Error.Text
	if err == nil {
		return "no error, want " + want
	}
	if actual := describe(err); actual != want {
		return "error " + actual + ", want " + want
	}
	return ""
}

func describe(err error) string {
	var known kinded
	if errors.As(err, &known) {
		return known.ErrorKind() + ": " + known.Error()
	}
	return "error without a kind: " + err.Error()
}

const shownBytes = 600

func abbreviate(raw json.RawMessage) string {
	if len(raw) > shownBytes {
		return string(raw[:shownBytes]) + "..."
	}
	return string(raw)
}
