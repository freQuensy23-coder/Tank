//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/migrations"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func names(t *testing.T) []string {
	t.Helper()
	entries, err := migrations.Files.ReadDir(".")
	must(t, err)
	found := make([]string, 0, len(entries))
	for _, entry := range entries {
		if name := entry.Name(); name != "agent_grants.sql" && len(name) > 4 && name[len(name)-4:] == ".sql" {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	return found
}

func applied(t *testing.T, s *store.Store) []string {
	t.Helper()
	return one[[]string](t, s, "SELECT array_agg(version ORDER BY version) FROM ops.schema_migrations")
}

func TestMigrateFillsAnEmptyDatabaseAndRepeats(t *testing.T) {
	s, ctx := open(t, testkit.EmptyPostgresURL(t), 4), testkit.Context(t)
	must(t, s.Migrate(ctx))
	same(t, applied(t, s), names(t))
	stamps := one[string](t, s, "SELECT string_agg(applied_at::text, ',' ORDER BY version) FROM ops.schema_migrations")
	must(t, s.Migrate(ctx))
	if again := one[string](t, s, "SELECT string_agg(applied_at::text, ',' ORDER BY version) FROM ops.schema_migrations"); again != stamps {
		t.Fatal("a repeated run applied a migration again")
	}
	columns, err := s.TableColumns(ctx)
	must(t, err)
	for _, spec := range model.All() {
		if !spec.ClickHouse && len(columns[string(spec.Name)]) == 0 {
			t.Errorf("no table for %s", spec.Name)
		}
	}
	idle(t, s)
}

func TestMigrateAdoptsADatabaseWithoutTheBaselineRow(t *testing.T) {
	s, ctx := open(t, testkit.PostgresURL(t), 4), testkit.Context(t)
	put(t, s, model.Tokens, "kept", record.Record{"token_id": "kept"})
	exec(t, s, "DELETE FROM ops.schema_migrations WHERE version='001_schema.sql'")
	must(t, s.Migrate(ctx))
	same(t, applied(t, s), names(t))
	get(t, s, model.Tokens, "kept")
}

func TestFailedMigrationLeavesNoTrace(t *testing.T) {
	s, ctx := open(t, testkit.EmptyPostgresURL(t), 4), testkit.Context(t)
	must(t, s.MigrateTo(ctx, "009_agent_session_generations.sql"))
	exec(t, s, "ALTER TABLE out.reaction_checkpoints ADD COLUMN metadata text")
	err := s.Migrate(ctx)
	refused(t, err, "ProgrammingError", "migration 010_reaction_checkpoint_metadata.sql")
	if versions := applied(t, s); versions[len(versions)-1] != "009_agent_session_generations.sql" {
		t.Fatal(versions)
	}
	exec(t, s, "ALTER TABLE out.reaction_checkpoints DROP COLUMN metadata")
	must(t, s.Migrate(ctx))
	same(t, applied(t, s), names(t))
}

func TestPort_upgrade_gives_existing_reaction_checkpoints_their_metadata(t *testing.T) {
	s, ctx := open(t, testkit.EmptyPostgresURL(t), 4), testkit.Context(t)
	legacy := record.Record{"event_id": "evt-legacy", "token_id": "test:T", "revision": 1, "market_truth": record.Record{"mta_id": "m"}}
	must(t, s.MigrateTo(ctx, "009_agent_session_generations.sql"))
	text, err := record.Canonical(legacy)
	must(t, err)
	exec(t, s, `INSERT INTO out.reaction_checkpoints(storage_key,document,immutable,event_id,token_id,revision)
		VALUES ('legacy',$1,true,'evt-legacy','test:T',1)`, text)
	must(t, s.Migrate(ctx))
	put(t, s, model.ReactionCheckpoints, "fresh", merged(legacy, record.Record{"revision": 2}), store.Immutable())
	same(t, one[[]string](t, s, "SELECT array_agg(metadata->>'revision' ORDER BY storage_key) FROM out.reaction_checkpoints"), []string{"2", "1"})
	if !one[bool](t, s, "SELECT bool_and(metadata = document - 'market_truth') FROM out.reaction_checkpoints") {
		t.Fatal("the metadata column differs from the document")
	}
	same(t, get(t, s, model.ReactionCheckpoints, "legacy"), legacy)
}

func TestPort_upgrade_drops_the_class_criterion_and_keeps_existing_assessments(t *testing.T) {
	s, ctx := open(t, testkit.EmptyPostgresURL(t), 4), testkit.Context(t)
	must(t, s.MigrateTo(ctx, "010_reaction_checkpoint_metadata.sql"))
	put(t, s, model.Events, "e", record.Record{"event_id": "e"})
	for n, key := range []string{"ems-legacy", "ems-frozen"} {
		text, err := record.Canonical(record.Record{
			"ems_id": key, "event_id": "e", "version": 1, "class": "MATERIAL", "criterion": "M1", "criterion_claim_id": "clm-legacy",
			"structural_gates": []any{}, "class_reasons": []any{"M1_VENUE"}, "dims": record.Record{}, "impact_horizon": record.Record{},
		})
		must(t, err)
		exec(t, s, `INSERT INTO evt.ems_assessments(storage_key,document,immutable,ems_id,event_id,version,class,criterion,
			class_reasons,cutoff,config_version,model_id,prompt_version)
			VALUES ($1,$2,$3,$1,'e',$4,'MATERIAL','M1',ARRAY['M1_VENUE'],now(),'c','m','p')`, key, text, n == 1, 2-n)
	}
	must(t, s.Migrate(ctx))
	put(t, s, model.Assessments, "ems-fresh", record.Record{
		"ems_id": "ems-fresh", "event_id": "e", "version": 3, "class": "MAJOR", "class_reasons": []any{"Agent judgment"},
	})
	columns, err := s.TableColumns(ctx)
	must(t, err)
	if slices.Contains(columns["evt.ems_assessments"], "criterion") {
		t.Error("the criterion column remains")
	}
	if n := one[int64](t, s, `SELECT count(*) FROM pg_constraint WHERE conrelid='evt.ems_assessments'::regclass
		AND conname IN ('required_criterion','required_gates')`); n != 0 {
		t.Errorf("%d checks remain", n)
	}
	rows := one[[]string](t, s, "SELECT array_agg(storage_key||' '||class||' '||immutable ORDER BY storage_key) FROM evt.ems_assessments")
	same(t, rows, []string{"ems-fresh MAJOR false", "ems-frozen MATERIAL true", "ems-legacy MATERIAL false"})
	same(t, get(t, s, model.Assessments, "ems-legacy")["criterion"], "M1")
	same(t, get(t, s, model.Assessments, "ems-fresh")["class"], "MAJOR")
}

func TestPort_migration_lock_serializes_concurrent_runners(t *testing.T) {
	url, ctx := testkit.EmptyPostgresURL(t), testkit.Context(t)
	var group sync.WaitGroup
	for range 3 {
		s := open(t, url, 2)
		group.Go(func() {
			if err := s.Migrate(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	same(t, applied(t, open(t, url, 2)), names(t))
}

func TestPort_cancelled_waiting_migration_does_not_keep_session_lock(t *testing.T) {
	url, ctx := testkit.EmptyPostgresURL(t), testkit.Context(t)
	owner, other := open(t, url, 4), open(t, url, 1)
	lock, ok, err := owner.AcquireSessionLock(ctx, "tank:migrations")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- other.Migrate(waiting) }()
	testkit.Eventually(t, 5*time.Second, func() bool {
		return one[bool](t, owner, `SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_database d ON d.oid=l.database
			WHERE l.locktype='advisory' AND NOT l.granted AND d.datname=current_database())`)
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(t, lock.Release(ctx))
	must(t, owner.Migrate(ctx))
	must(t, other.Migrate(ctx))
	idle(t, other)
}

func TestPort_deployed_agent_role_select_only(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	must(t, s.ApplyGrants(ctx))
	must(t, s.ApplyGrants(ctx))
	agent, err := pgx.Connect(ctx, testkit.AgentRoleURL(t, s))
	must(t, err)
	defer func() { must(t, agent.Close(ctx)) }()
	var readOnly string
	must(t, agent.QueryRow(ctx, "SHOW transaction_read_only").Scan(&readOnly))
	if readOnly != "on" {
		t.Errorf("transaction_read_only is %s", readOnly)
	}
	for _, table := range []string{
		"reg.tokens", "ingest.source_items", "evt.events", "mkt.supply_obs", "ana.decisions", "out.alerts", "ops.jobs",
		"scout.expansion_proposals", "qa.reviews",
	} {
		var count int
		if err := agent.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			t.Errorf("%s: %v", table, err)
		}
	}
	_, err = agent.Exec(ctx, "SET default_transaction_read_only = off")
	must(t, err)
	for _, sql := range []string{
		"INSERT INTO reg.tokens(storage_key,document,token_id) VALUES ('forbidden','{}','forbidden')",
		"DELETE FROM evt.events WHERE false", "UPDATE ops.jobs SET status='DONE' WHERE false",
	} {
		_, err := agent.Exec(ctx, sql)
		var state interface{ SQLState() string }
		if !errors.As(err, &state) || state.SQLState() != "42501" {
			t.Errorf("%s: %v", sql, err)
		}
	}
}

func TestPort_fresh_sql_lifecycle_clock(t *testing.T) {
	s := testkit.Postgres(t)
	at := iso(now())
	exec(t, s, `INSERT INTO ops.jobs(storage_key,document,job_id,type,priority,idem_key,status,attempts,max_attempts,run_after)
		VALUES('j',$1,'j','CUSTOM',1,'j','QUEUED',0,2,$2)`,
		`{"job_id":"j","type":"CUSTOM","priority":1,"idem_key":"j","payload":{},"status":"QUEUED","attempts":0,"max_attempts":2,"run_after":"`+at+`"}`, at)
	job := get(t, s, model.Jobs, "j")
	same(t, job["created_at_prec"], "COLLECTION_ONLY")
	same(t, job["created_at_prec_reason"], nil)
	exec(t, s, `UPDATE ops.jobs SET status='FAILED',document=jsonb_set(document,'{status}','"FAILED"') WHERE job_id='j'`)
	row := object(t, s, "SELECT to_jsonb(j) FROM ops.jobs j")
	same(t, row["finished_at_prec"], "COLLECTION_ONLY")
	same(t, record.Map(row, "document")["finished_at_prec"], "COLLECTION_ONLY")
	same(t, record.Map(row, "document")["attempts"], json.Number("0"))
}
