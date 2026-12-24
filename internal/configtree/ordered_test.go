package configtree

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func unordered(value any) any {
	switch value := value.(type) {
	case Mapping:
		out := map[string]any{}
		for _, pair := range value {
			out[pair.Key] = unordered(pair.Value)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = unordered(item)
		}
		return out
	}
	return value
}

func TestOrderedLoadHasTheSameValuesAsSafeLoad(t *testing.T) {
	paths, err := filepath.Glob("../../config/*.yaml")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no configuration files: %v", err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := SafeLoad(data)
		if err != nil {
			t.Fatal(err)
		}
		got, err := SafeLoadOrdered(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(unordered(got), want) {
			t.Errorf("%s differs", path)
		}
	}
}

func TestOrderedLoadKeepsFileOrderAndMergeRules(t *testing.T) {
	got, err := SafeLoadOrdered([]byte("b: &b {x: 1, y: 2}\nc: &c {y: 3, z: 4}\nd: {w: 0, <<: [*b, *c], x: 9}\nb: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Mapping{
		{"b", 5},
		{"c", Mapping{{"y", 3}, {"z", 4}}},
		{"d", Mapping{{"y", 2}, {"z", 4}, {"x", 9}, {"w", 0}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestOrderedLoadRefusesBrokenInput(t *testing.T) {
	for text, want := range map[string]string{
		"a: [\n":        "yaml:",
		"a: 1\n---\nb:": "expected a single document",
		"<<: [1]\n":     "YAML merge of a non-mapping at line 1",
	} {
		if _, err := SafeLoadOrdered([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("SafeLoadOrdered(%q) error = %v, want %q", text, err, want)
		}
	}
	if got, err := SafeLoadOrdered(nil); got != nil || err != nil {
		t.Errorf("empty input gave %v, %v", got, err)
	}
}

func TestVersionUsesOnlyAFullCommit(t *testing.T) {
	captured := map[string][]byte{"a.yaml": []byte("x: 1\n")}
	commit := strings.Repeat("a", 40)
	if got := Version(captured, commit); got != commit {
		t.Errorf("got %q", got)
	}
	for _, build := range []string{"", commit[1:], strings.ToUpper(commit)} {
		if got := Version(captured, build); got != "dev."+Digest(captured) {
			t.Errorf("Version(%q) = %q", build, got)
		}
	}
}
