package migrations

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const reference = "../../../src/tank"

func TestMigrationsMatchThePythonRelease(t *testing.T) {
	embedded, err := fs.Glob(Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var added []string
	for _, name := range embedded {
		if _, err := os.Stat(filepath.Join(reference, "migrations", name)); err != nil {
			added = append(added, name)
		}
	}
	if want := []string{"015_agent_history.sql", "016_ops_notice_token_context.sql"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("migrations only in Go: %v, want %v", added, want)
	}
	files, err := filepath.Glob(filepath.Join(reference, "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Python migrations: %v", err)
	}
	for _, file := range files {
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Files.ReadFile(filepath.Base(file))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the Python migration", filepath.Base(file))
		}
	}
}

func TestAgentGrantsMatchThePythonRelease(t *testing.T) {
	want, err := os.ReadFile(filepath.Join(reference, "agent_grants.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if AgentGrants != string(want) {
		t.Error("agent_grants.sql differs from the Python file")
	}
}
