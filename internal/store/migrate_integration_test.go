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
	if again, err := store.MigrationScript(store.Versions()); err != nil || again != "" {
		t.Fatalf("%q %v", again, err)
	}
	const contents = `SELECT string_agg(version || applied_at, ',') || (SELECT count(*) FROM pg_class WHERE relnamespace = 'tank'::regnamespace) FROM tank.schema_migrations`
	before := one[string](t, s, contents, nil)
	_, err = s.Exec(ctx, "BEGIN; SET LOCAL ROLE tank_owner;\n"+script+"COMMIT")
	refused(t, err, "DuplicateSchema", `schema "tank" already exists`)
	if after := one[string](t, s, contents, nil); after != before {
		t.Fatalf("before %s, after %s", before, after)
	}
	exec(t, s, "INSERT INTO tank.schema_migrations (version) VALUES ('9999_future')")
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "9999_future")
}

func TestADatabaseAtAnotherVersionIsRefused(t *testing.T) {
	ctx, s := testkit.Context(t), testkit.Postgres(t)
	must(t, s.CheckVersion(ctx))
	_, err := testkit.Admin(t, s).Exec(ctx, "UPDATE tank.schema_migrations SET version = '0000_older' WHERE version = '0001_baseline'")
	must(t, err)
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "The database has the migrations [0000_older 0002_wake_schedule], this binary needs [0001_baseline 0002_wake_schedule]")
}

func TestTheServiceRoleCannotApplyTheBaseline(t *testing.T) {
	s, err := store.Open(testkit.Context(t), store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	defer s.Close()
	script, err := store.MigrationScript(nil)
	must(t, err)
	_, err = s.Exec(testkit.Context(t), "BEGIN; SET LOCAL ROLE tank;\n"+script+"COMMIT")
	refused(t, err, "RaiseException", "run the baseline as the owner role")
	if applied, err := s.Applied(testkit.Context(t)); err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
}
