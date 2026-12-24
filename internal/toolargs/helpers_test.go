package toolargs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const toolsFile = "skills/tank-event-analyst/tools.json"

func files(t testing.TB) map[string][]byte {
	t.Helper()
	found := map[string][]byte{}
	for _, name := range []string{"registry.yaml", "sources.yaml", toolsFile} {
		raw, err := os.ReadFile(filepath.Join("testdata/config", name))
		if err != nil {
			t.Fatal(err)
		}
		found[name] = raw
	}
	return found
}

func build(t testing.TB, files map[string][]byte) (*toolargs.Contract, error) {
	t.Helper()
	gen, err := config.NewTestGeneration(testkit.Generation(t).Settings(), files, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	names, err := identity.New(identity.Deps{Gen: gen})
	if err != nil {
		return nil, err
	}
	return toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
}

func contract(t testing.TB) *toolargs.Contract {
	t.Helper()
	c, err := build(t, files(t))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func recorded(run func(tool string, value any) (string, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return run(text(args[0]), args[1])
	}
}

func field(v any, path ...string) any {
	fields, _ := v.(record.Record)
	return record.Path(fields, path...)
}
