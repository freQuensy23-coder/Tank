package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCaptureTreeAndDigest(t *testing.T) {
	dir := t.TempDir()
	want := loadVectors(t).Tree
	for name, content := range want.Files {
		write(t, dir, name, content)
	}
	captured, err := CaptureTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range captured {
		names = append(names, name)
	}
	if !reflect.DeepEqual(sorted(names), want.Captured) || strings.Join(want.Captured, ",") != "a.yaml,sub/b.json,sub/notes.md" {
		t.Fatalf("captured %v", names)
	}

	version, err := ConfigVersion(dir)
	if err != nil {
		t.Fatal(err)
	}
	if version != want.Version {
		t.Fatalf("version %q, Python %q", version, want.Version)
	}
	if err := os.Symlink(filepath.Join(dir, "a.yaml"), filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureTree(dir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("a versioned symlink must fail: %v", err)
	}
	if _, err := CaptureTree(t.TempDir()); err == nil {
		t.Fatal("an empty configuration must fail")
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestBuildVersion(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "registry.yaml", "tokens: []\n")
	captured, err := CaptureTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	digest := Digest(captured)
	defer func(saved string) { Build = saved }(Build)
	commit := strings.Repeat("ab", 20)
	for build, want := range map[string]string{"": "dev." + digest, "dev": "dev." + digest, commit: commit, "abc": "dev." + digest} {
		Build = build
		if got, err := ConfigVersion(dir); err != nil || got != want {
			t.Errorf("build %q: %q %v, want %q", build, got, err, want)
		}
	}
}
