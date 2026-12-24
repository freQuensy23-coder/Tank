//go:build integration

package store_test

import (
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheScriptBringsAnEmptyDatabaseToTheVersionOfTheBinary(t *testing.T) {
	ctx := testkit.Context(t)
	s, err := store.Open(ctx, store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	defer s.Close()
	if applied, err := s.Applied(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "The database has the migrations [], this binary needs [0001_baseline")
	script, err := store.MigrationScript(nil)
	must(t, err)
	exec(t, s, "BEGIN; SET LOCAL ROLE tank_owner;\n"+script+"COMMIT")
	must(t, s.CheckVersion(ctx))
	if applied, err := s.Applied(ctx); err != nil || !slices.Equal(applied, store.Versions()) {
		t.Fatalf("%v %v", applied, err)
	}
	exec(t, s, "INSERT INTO tank.schema_migrations (version) VALUES ('9999_future')")
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "9999_future")
}
