package testkit

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

type variables map[string]string

func (v variables) Lookup(name string) (string, bool) {
	value, ok := v[name]
	return value, ok
}

func Generation(t testing.TB) *config.Generation {
	t.Helper()
	return generation(t, t.TempDir(), "postgresql://127.0.0.1:1/tank_test_absent")
}

func RepoRoot(t testing.TB) string {
	t.Helper()
	return testutil.Root()
}

func generation(t testing.TB, data, databaseURL string) *config.Generation {
	t.Helper()
	settings, err := config.Load(variables{
		"TANK_DATA_DIR":              data,
		"TANK_CONFIG_DIR":            filepath.Join(RepoRoot(t), "config"),
		"TANK_DATABASE_URL":          databaseURL,
		"TANK_CODEX_AUTH_PATH":       filepath.Join(data, "codex", "auth.json"),
		"TANK_TOKEN_CONTEXT_ENABLED": "false",
		"TANK_BUILD_SHA":             strings.Repeat("0", 40),
	}, variables{}, quiet())
	if err != nil {
		t.Fatalf("load test settings: %v", err)
	}
	gen, err := config.Resolve(settings)
	if err != nil {
		t.Fatalf("resolve test configuration: %v", err)
	}
	return gen
}
