//go:build integration

package store_test

import (
	osexec "os/exec"
	"slices"
	"strings"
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
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "The database has the migrations [0000_older 0002_deep_research], this binary needs [0001_baseline 0002_deep_research]")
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

func TestTheSecondMigrationKeepsOldRowsAndCancelsTheConditionsOfDecisions(t *testing.T) {
	ctx := testkit.Context(t)
	s, err := store.Open(ctx, store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	defer s.Close()
	script, err := store.MigrationScript(nil)
	must(t, err)
	const mark = "INSERT INTO tank.schema_migrations (version) VALUES ('0001_baseline');\n"
	first, second, found := strings.Cut(script, mark)
	if !found {
		t.Fatal("the script does not record its first migration")
	}
	const wrap = "BEGIN; SET LOCAL ROLE tank_owner;\n"
	exec(t, s, wrap+first+mark+"COMMIT")
	exec(t, s, `INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class, major_at, assessment, reviews)
VALUES ('EVT-1', 's', '{}', '[]', 'OPEN', 'RUMOR', false, 'LOW', now(), now(), 'MAJOR', now(), '{"dims": {}}', '[]')`)
	exec(t, s, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
SELECT 'EVT-1', row_number() OVER (), kind, 'MAJOR', '{}', '{}', '{}', '{}', false, 'b', now() FROM unnest(ARRAY['PRELIMINARY','PARTIAL','FULL','UPDATE']) kind`)
	exec(t, s, `INSERT INTO tank.watches (watch_id, event_id, kind, token_id, origin, text, expr, expires_at, status, fired_at, needs_clear, created_at)
VALUES ('armed', 'EVT-1', 'METRIC', 'T', 'DECISION', 't', '{"a": 1}', now(), 'ARMED', NULL, false, now()), ('fired', 'EVT-1', 'METRIC', 'T', 'DECISION', 't', '{"a": 1}', now(), 'FIRED', now(), false, now()),
  ('own', 'EVT-1', 'METRIC', 'T', 'ANALYST', 't', '{"a": 1}', now(), 'ARMED', NULL, false, now()),
  ('repriced', 'EVT-1', 'METRIC', 'T', 'ANALYST', 't', '{"all": [{"metric": "mt.move_class"}, {"metric": "price.repricing_band"}]}', now(), 'ARMED', NULL, false, now())`)
	exec(t, s, wrap+second+"COMMIT")
	exec(t, s, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ('EVT-1', 5, 'FIRST', 'MATERIAL', '{}', '{}', '{}', '{}', false, 'b', now())`)
	const state = `SELECT (SELECT string_agg(watch_id || ' ' || status, ', ' ORDER BY watch_id) FROM tank.watches) || ' | ' ||
  (SELECT string_agg(kind, ' ' ORDER BY version) FROM tank.cards) || ' | ' || (SELECT assessment::text FROM tank.events)`
	if got := one[string](t, s, state, nil); got != `armed CANCELLED, fired FIRED, own ARMED, repriced CANCELLED | PRELIMINARY PARTIAL FULL UPDATE FIRST | {"dims": {}}` {
		t.Fatal(got)
	}
}

func TestARollbackWithdrawsWhatThePreviousReleaseDoesNotKnow(t *testing.T) {
	const helper = `. ../../scripts/deploy/schema.sh
stop_service() { [ "$*" = "tank 75" ]; }
admin() { case "$*" in *to_regclass*) echo t ;; *count*) echo 1 ;; *) cat >&2 ;; esac; }
withdraw_ahead`
	run := osexec.Command("bash", "-euc", helper)
	var script strings.Builder
	run.Stderr = &script
	must(t, run.Run())
	s := testkit.Postgres(t)
	exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ('EVT-1', 's', 'OPEN', 'RUMOR', false, 'LOW', now(), now())`)
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('S', 'EVT-1', 'OPEN', now(), now(), '{}', 'm', 'p')`)
	exec(t, s, `INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content, created_at) VALUES
  ('S', 1, 'INPUT', 'research:EVT-1', 4, '{}', now()), ('S', NULL, 'INPUT', 'research:EVT-1:1', 4, '{}', now()),
  ('S', NULL, 'INPUT', 'wake:CND-1:20261224T0000', 3, '{}', now()), ('S', NULL, 'INPUT', 'watch:CND-2', 1, '{}', now())`)
	exec(t, s, `INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, every_min, due_at, expires_at, status, created_at)
VALUES ('CND-1', 'EVT-1', 'SCHEDULE', 'ANALYST', 't', 30, now(), now(), 'ARMED', now())`)
	exec(t, s, `INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at)
VALUES ('CND-2', 'EVT-1', 'REVIEW', 'ANALYST', 't', now(), now(), 'ARMED', now())`)
	_, err := testkit.Admin(t, s).Exec(testkit.Context(t), "BEGIN;"+script.String()+"COMMIT; RESET ROLE")
	must(t, err)
	const state = `SELECT (SELECT string_agg(dedup_key, ' ' ORDER BY id) FROM tank.agent_messages) || ' | ' ||
  (SELECT string_agg(watch_id || ' ' || status, ' ' ORDER BY watch_id) FROM tank.watches)`
	if got := one[string](t, s, state, nil); got != "research:EVT-1 watch:CND-2 | CND-1 CANCELLED CND-2 ARMED" {
		t.Fatal(got)
	}
}
