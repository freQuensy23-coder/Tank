//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheSchemaScriptsRunGreen(t *testing.T) {
	s := testkit.Postgres(t)
	output := testkit.RunScript(t, s, string(testkit.Fixture(t, "schema/smoke.sql")))
	if output[len(output)-1] != "ALL CHECKS PASSED" {
		t.Fatalf("last line %q", output[len(output)-1])
	}
	moved := testkit.RunScript(t, s, string(testkit.Fixture(t, "schema/moves.sql")))
	checks := map[string]int{}
	for _, line := range slices.Concat(output, moved) {
		word, _, _ := strings.Cut(line, " ")
		checks[word]++
	}
	if checks["ok"] < 80 || checks["refused"] < 100 {
		t.Fatalf("only %d checks and %d refusals ran", checks["ok"], checks["refused"])
	}
	if last := moved[len(moved)-1]; !strings.Contains(last, "it allows no second UPDATE card") {
		t.Fatalf("last line %q", last)
	}
}

type rights struct {
	insert, remove bool
	update         string
}

var serviceRights = map[string]rights{
	"feeds":                 {insert: true, update: "*"},
	"items":                 {insert: true, update: "*"},
	"events":                {insert: true, update: "*"},
	"agent_sessions":        {insert: true, update: "*"},
	"watches":               {insert: true, update: "*"},
	"telegram_messages":     {insert: true, update: "*"},
	"agent_messages":        {insert: true, update: "seq", remove: true},
	"event_items":           {insert: true, update: "event_id"},
	"token_analyses":        {insert: true, update: "action,decision,decided_at", remove: true},
	"cards":                 {insert: true, update: "reviews"},
	"calls":                 {insert: true, update: "closed_at,closed_by"},
	"token_sheets":          {insert: true, update: "revision,status,decided_at,decided_by"},
	"capture_targets":       {insert: true, update: "*", remove: true},
	"supply_obs":            {insert: true, remove: true},
	"schema_migrations":     {},
	"preserved_market_days": {},
}

var agentTables = []string{"items", "events", "event_items", "token_analyses", "cards", "calls", "watches", "supply_obs"}

type column struct {
	TableName, ColumnName string
	Generated             bool
}

func schemaColumns(t *testing.T, s *store.Store) map[string][]column {
	t.Helper()
	found, err := store.Collect[column](testkit.Context(t), s, `SELECT c.relname::text AS table_name, a.attname::text AS column_name, a.attgenerated <> '' AS generated
FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
WHERE c.relnamespace = 'tank'::regnamespace AND c.relkind IN ('r', 'v') AND a.attnum > 0 AND NOT a.attisdropped ORDER BY 1, a.attnum`, nil)
	must(t, err)
	tables := map[string][]column{}
	for _, c := range found {
		tables[c.TableName] = append(tables[c.TableName], c)
	}
	return tables
}

func checkRight(t *testing.T, conn *pgx.Conn, statement string, allowed bool) {
	t.Helper()
	_, err := conn.Exec(testkit.Context(t), statement)
	if got := fault.KindOf(store.Classify(t.Context(), err)); allowed && err != nil || !allowed && got != "InsufficientPrivilege" {
		t.Errorf("%s: allowed %v, got %v", statement, allowed, err)
	}
}

func checkRights(t *testing.T, conn *pgx.Conn, tables map[string][]column, read func(string) bool, write map[string]rights) {
	t.Helper()
	for table, columns := range tables {
		right := write[table]
		var names []string
		for _, c := range columns {
			if !c.Generated {
				names = append(names, c.ColumnName)
			}
			allowed := right.update == "*" || slices.Contains(strings.Split(right.update, ","), c.ColumnName)
			if table != "preserved_market_days" {
				checkRight(t, conn, "UPDATE tank."+table+" SET "+c.ColumnName+" = DEFAULT", allowed)
			}
		}
		checkRight(t, conn, "SELECT * FROM tank."+table, read(table))
		if table == "preserved_market_days" {
			continue
		}
		values := strings.TrimSuffix(strings.Repeat("NULL,", len(names)), ",")
		checkRight(t, conn, "INSERT INTO tank."+table+" ("+strings.Join(names, ",")+") OVERRIDING SYSTEM VALUE SELECT "+values+" WHERE false", right.insert)
		checkRight(t, conn, "DELETE FROM tank."+table, right.remove)
		checkRight(t, conn, "TRUNCATE tank."+table, false)
		checkRight(t, conn, "ALTER TABLE tank."+table+" ADD COLUMN extra text", false)
		checkRight(t, conn, "DROP TABLE tank."+table, false)
	}
	for _, statement := range []string{
		"CREATE TABLE tank.extra (a int)", "DROP SCHEMA tank CASCADE", "SET ROLE tank_owner", "SET ROLE postgres",
		"DROP VIEW tank.preserved_market_days",
		"ALTER TABLE tank.capture_targets DISABLE TRIGGER capture_targets_notify",
	} {
		checkRight(t, conn, statement, false)
	}
}

func connected(t *testing.T, target string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(testkit.Context(t), target)
	must(t, err)
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
	return conn
}

func TestTheServiceChangesOnlyWhatItsRightsName(t *testing.T) {
	s := testkit.Postgres(t)
	tables := schemaColumns(t, s)
	if len(tables) != len(serviceRights) {
		t.Fatalf("%d tables and views, rights are listed for %d", len(tables), len(serviceRights))
	}
	conn := connected(t, s.Pool().Config().ConnString())
	checkRights(t, conn, tables, func(string) bool { return true }, serviceRights)
}

func TestTheAgentRolesOnlyRead(t *testing.T) {
	s := testkit.Postgres(t)
	tables := schemaColumns(t, s)
	for name, target := range map[string]string{
		"tank_agent": testkit.AgentRoleURL(t, s), "tank_replay_agent": testkit.ReplayAgentRoleURL(t, s),
	} {
		t.Run(name, func(t *testing.T) {
			conn := connected(t, target)
			for _, statement := range []string{
				"INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('AAVE', 'UNLOCKS', now(), '{}')",
				"UPDATE tank.events SET class = 'LOW'", "DELETE FROM tank.items",
				"CREATE TEMPORARY TABLE extra (a int)", "CREATE TEMPORARY TABLE extra AS SELECT 1", "SELECT 1 INTO TEMPORARY extra",
			} {
				_, err := conn.Exec(testkit.Context(t), statement)
				refused(t, store.Classify(t.Context(), err), "ReadOnlySqlTransaction", "read-only transaction")
			}
			_, err := conn.Exec(testkit.Context(t), "SET default_transaction_read_only = off")
			must(t, err)
			checkRights(t, conn, tables, func(table string) bool { return slices.Contains(agentTables, table) }, nil)
		})
	}
}
