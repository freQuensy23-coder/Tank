//go:build integration

package testkit

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
)

func TestPort_external_schema_clones_isolate_writes(t *testing.T) {
	ctx := Context(t)
	first, second := Postgres(t), Postgres(t)
	if _, err := first.Pool().Exec(ctx, "CREATE TABLE public.template_isolation (value integer NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	var absent bool
	if err := second.Pool().QueryRow(ctx, "SELECT to_regclass('public.template_isolation') IS NULL").Scan(&absent); err != nil {
		t.Fatal(err)
	}
	if !absent {
		t.Fatal("a write in one database is visible in the other")
	}
	var versions []string
	if err := second.Pool().QueryRow(ctx, "SELECT array_agg(version ORDER BY version) FROM ops.schema_migrations").Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if len(versions) < 16 || versions[0] != "001_schema.sql" || !slices.Contains(versions, "015_agent_history.sql") {
		t.Fatalf("migrations %v", versions)
	}
}

func TestEmptyDatabaseHasNoSchema(t *testing.T) {
	ctx := Context(t)
	conn, err := pgx.Connect(ctx, EmptyPostgresURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer closeAdmin(conn)
	var absent bool
	if err := conn.QueryRow(ctx, "SELECT to_regnamespace('ops') IS NULL").Scan(&absent); err != nil {
		t.Fatal(err)
	}
	if !absent {
		t.Fatal("the empty database has the schema ops")
	}
}

func TestDatabasesAreDroppedWithTheTest(t *testing.T) {
	var postgres, market string
	t.Run("owner", func(t *testing.T) {
		postgres = Postgres(t).Pool().Config().ConnConfig.Database
		market = ClickHouse(t).Database()
	})
	ctx := Context(t)
	admin := connectAdmin(ctx, t, adminURL(t))
	defer closeAdmin(admin)
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)", postgres).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if postgres == "" || exists {
		t.Fatalf("the database %q remains", postgres)
	}
	client, err := clickhouse.New(os.Getenv(clickhouseVariable), nil, nil, "mkt")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	rows, err := client.Rows(ctx, "SELECT name FROM system.databases WHERE name = {name:String}", clickhouse.Params{"name": market})
	if err != nil {
		t.Fatal(err)
	}
	if market == "" || len(rows) != 0 {
		t.Fatalf("the database %q remains", market)
	}
}

func TestDatabasesCanBeCreatedConcurrently(t *testing.T) {
	names := make([]string, 8)
	var group sync.WaitGroup
	for i := range names {
		group.Go(func() { names[i] = PostgresURL(t) })
	}
	group.Wait()
	slices.Sort(names)
	if names[0] == "" || len(slices.Compact(names)) != 8 {
		t.Fatal("concurrent creation did not give eight databases")
	}
}

func TestAgentRoleReadsAndCannotWrite(t *testing.T) {
	ctx := Context(t)
	owner := Postgres(t)
	agent, err := pgx.Connect(ctx, AgentRoleURL(t, owner))
	if err != nil {
		t.Fatal(err)
	}
	defer closeAdmin(agent)
	var user, database string
	var events int
	if err := agent.QueryRow(ctx, "SELECT current_user, current_database(), (SELECT count(*) FROM evt.events)").Scan(&user, &database, &events); err != nil {
		t.Fatal(err)
	}
	if user != agentRole || database != owner.Pool().Config().ConnConfig.Database {
		t.Fatalf("connected as %s to %s", user, database)
	}
	checkRefusal(ctx, t, agent, "DELETE FROM ops.jobs", "25006")
	if _, err := agent.Exec(ctx, "SET default_transaction_read_only = off"); err != nil {
		t.Fatal(err)
	}
	checkRefusal(ctx, t, agent, "DELETE FROM ops.jobs", "42501")
}

func checkRefusal(ctx context.Context, t *testing.T, conn *pgx.Conn, statement, code string) {
	t.Helper()
	_, err := conn.Exec(ctx, statement)
	var refusal *pgconn.PgError
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("%s: %v, want code %s", statement, err, code)
	}
}

func TestClickHouseDatabaseIsOwnAndWritable(t *testing.T) {
	ctx := Context(t)
	first, second := ClickHouse(t), ClickHouse(t)
	if first.Database() == second.Database() || !strings.HasPrefix(first.Database(), "mkt_test_") {
		t.Fatalf("databases %s and %s", first.Database(), second.Database())
	}
	if err := first.Exec(ctx, "CREATE TABLE mkt.sample (n UInt64) ENGINE = MergeTree ORDER BY n", nil); err != nil {
		t.Fatal(err)
	}
	if err := first.Insert(ctx, "mkt.sample", [][]byte{[]byte(`{"n":7}`)}); err != nil {
		t.Fatal(err)
	}
	rows, err := first.Rows(ctx, "SELECT n FROM mkt.sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows %v", rows)
	}
	if _, err := second.Rows(ctx, "SELECT n FROM mkt.sample", nil); err == nil {
		t.Fatal("a table of one database is visible in the other")
	}
}

func TestEnvIsConnected(t *testing.T) {
	env := NewEnv(t)
	settings := env.Gen.Settings()
	if settings.DataDir != env.Data {
		t.Fatalf("data directory %s, configuration %s", env.Data, settings.DataDir)
	}
	parsed, err := pgx.ParseConfig(settings.DatabaseURL.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Database != env.Store.Pool().Config().ConnConfig.Database {
		t.Fatalf("configured database %s", parsed.Database)
	}
	if !env.Clock.Now().Equal(Now()) {
		t.Fatalf("clock %s", env.Clock.Now())
	}
	if _, ok, err := env.Queue.Claim(Context(t)); err != nil || ok {
		t.Fatalf("claim from an empty queue: %v, %v", ok, err)
	}
}
