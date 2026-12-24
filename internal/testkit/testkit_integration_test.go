//go:build integration

package testkit

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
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
	if err := second.CheckVersion(ctx); err != nil {
		t.Fatal(err)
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
	if err := conn.QueryRow(ctx, "SELECT to_regnamespace('tank') IS NULL").Scan(&absent); err != nil {
		t.Fatal(err)
	}
	if !absent {
		t.Fatal("the empty database has the schema tank")
	}
}

func TestDatabasesAreDroppedWithTheTest(t *testing.T) {
	var postgres, market string
	t.Run("owner", func(t *testing.T) {
		postgres = Postgres(t).Pool().Config().ConnConfig.Database
		client := ClickHouse(t)
		market = client.Database()
		for _, statement := range []string{
			"CREATE DATABASE " + market + "_new_1",
			"CREATE TABLE mkt.preserved_days (day Date) ENGINE = MergeTree ORDER BY day",
			"CREATE TABLE " + market + "_new_1.kept (day Date) ENGINE = MergeTree ORDER BY day TTL day + INTERVAL 1 DAY WHERE day NOT IN (SELECT day FROM mkt.preserved_days)",
		} {
			if err := client.Exec(Context(t), statement, nil); err != nil {
				t.Fatal(err)
			}
		}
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
	rows, err := client.Rows(ctx, "SELECT name FROM system.databases WHERE startsWith(name, {name:String})", clickhouse.Params{"name": market})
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

func TestTheServiceUsesTheRoleOfProduction(t *testing.T) {
	ctx, s := Context(t), Postgres(t)
	role, _, err := store.One[string](ctx, s, "SELECT current_user::text", nil)
	if err != nil || role != serviceRole {
		t.Fatalf("%s %v", role, err)
	}
	for _, statement := range []string{
		"DELETE FROM tank.items",
		"ALTER TABLE tank.items ADD COLUMN extra text",
		"INSERT INTO tank.schema_migrations (version) VALUES ('x')",
	} {
		if _, err := s.Exec(ctx, statement); fault.KindOf(err) != "InsufficientPrivilege" {
			t.Errorf("%s: %v", statement, err)
		}
	}
	var owners []string
	if err := Admin(t, s).QueryRow(ctx, "SELECT array_agg(DISTINCT tableowner::text) FROM pg_tables WHERE schemaname='tank'").Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(owners, []string{ownerRole}) {
		t.Fatalf("owners %v", owners)
	}
}

func TestAgentRolesReadAndCannotWrite(t *testing.T) {
	ctx := Context(t)
	service := Postgres(t)
	for role, target := range map[string]string{
		agentRole: AgentRoleURL(t, service), replayAgentRole: ReplayAgentRoleURL(t, service),
	} {
		agent, err := pgx.Connect(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		defer closeAdmin(agent)
		var user, database string
		var events int
		if err := agent.QueryRow(ctx, "SELECT current_user, current_database(), (SELECT count(*) FROM tank.events)").Scan(&user, &database, &events); err != nil {
			t.Fatal(err)
		}
		if user != role || database != databaseOf(service) {
			t.Fatalf("connected as %s to %s", user, database)
		}
		checkRefusal(ctx, t, agent, "DELETE FROM tank.events", "25006")
		if _, err := agent.Exec(ctx, "SET default_transaction_read_only = off"); err != nil {
			t.Fatal(err)
		}
		checkRefusal(ctx, t, agent, "DELETE FROM tank.events", "42501")
		checkRefusal(ctx, t, agent, "SELECT * FROM tank.feeds", "42501")
	}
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
	found, err := first.Rows(ctx, "SELECT count() AS n FROM system.tables WHERE database = {name:String}", clickhouse.Params{"name": first.Database()})
	if err != nil || record.PyStr(found[0]["n"]) != "6" {
		t.Fatalf("market tables %v %v", found, err)
	}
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
}

func askClickHouse(t *testing.T, target, statement string) (status int, answer string) {
	t.Helper()
	req, err := http.NewRequestWithContext(Context(t), http.MethodPost, target, strings.NewReader(statement))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, strings.TrimSpace(readAll(t, resp))
}

func TestTheClickHouseAgentReadsAndCannotWrite(t *testing.T) {
	service, other := ClickHouse(t), ClickHouse(t)
	target := ClickHouseAgentURL(t, service)
	if status, answer := askClickHouse(t, target, "SELECT count() FROM "+service.Database()+".trades"); status != http.StatusOK || answer != "0" {
		t.Fatalf("%d %s", status, answer)
	}
	for _, statement := range []string{
		"INSERT INTO mkt.trades SELECT * FROM mkt.trades", "TRUNCATE TABLE mkt.trades", "DROP TABLE mkt.trades",
		"CREATE TABLE mkt.extra (a Int8) ENGINE = Memory", "ALTER TABLE mkt.trades DELETE WHERE 1", "SELECT 1 SETTINGS readonly = 0",
	} {
		status, answer := askClickHouse(t, target, strings.ReplaceAll(statement, "mkt.", service.Database()+"."))
		if status == http.StatusOK || !strings.Contains(answer, "(READONLY)") && !strings.Contains(answer, "(ACCESS_DENIED)") {
			t.Errorf("%s: %d %s", statement, status, answer)
		}
	}
	if _, answer := askClickHouse(t, target, "SELECT count() FROM "+other.Database()+".trades"); !strings.Contains(answer, "(ACCESS_DENIED)") {
		t.Errorf("the agent of one database reads another: %s", answer)
	}
}
