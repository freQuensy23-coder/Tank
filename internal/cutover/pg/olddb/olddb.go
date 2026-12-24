//go:build integration

package olddb

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	Alerts = "-1001"
	Ops    = "-1002"

	insertRows = `INSERT INTO %s (%c) OVERRIDING SYSTEM VALUE SELECT %c FROM jsonb_populate_recordset(NULL::%s, @rows::jsonb)`
	columnsSQL = `SELECT string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position) FROM information_schema.columns
WHERE table_schema || '.' || table_name = $1 AND is_generated = 'NEVER'`
)

func Now() time.Time { return time.Date(2026, 12, 24, 1, 40, 0, 0, time.UTC) }

func Names() map[string]int64 { return map[string]int64{"mock": -2001, "mock-alerts": -2002} }

func path(t testing.TB, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "testdata", name)
}

func Sources(t testing.TB) record.Record {
	t.Helper()
	sources, err := testkit.Generation(t).YAML("sources.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

func Exec(t testing.TB, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(testkit.Context(t), sql, args...); err != nil {
		t.Fatalf("%.200s: %v", sql, err)
	}
}

func Schema(t testing.TB, admin *pgx.Conn) {
	t.Helper()
	Exec(t, admin, `DO $$ BEGIN EXECUTE format('GRANT CREATE ON DATABASE %I TO tank', current_database()); END $$`)
	Exec(t, admin, `SET ROLE tank`)
	Exec(t, admin, `CREATE SCHEMA IF NOT EXISTS ops`)
	Exec(t, admin, `CREATE TABLE IF NOT EXISTS ops.schema_migrations (version text PRIMARY KEY, sha256 text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`)
	files, err := filepath.Glob(path(t, "migrations/*.sql.gz"))
	if err != nil || len(files) != 14 {
		t.Fatalf("migrations: %d, %v", len(files), err)
	}
	for _, file := range files {
		if _, err := admin.PgConn().Exec(testkit.Context(t), string(testkit.Fixture(t, file))).ReadAll(); err != nil {
			t.Fatalf("%s: %v", filepath.Base(file), err)
		}
		Exec(t, admin, `INSERT INTO ops.schema_migrations (version, sha256) VALUES ($1, '')`, strings.TrimSuffix(filepath.Base(file), ".sql.gz"))
	}
	Exec(t, admin, `RESET ROLE`)
	Exec(t, admin, `RESET search_path`)
}

func Fill(t testing.TB, admin *pgx.Conn) {
	t.Helper()
	tables := []string{}
	found := map[string][]json.RawMessage{}
	for line := range bytes.Lines(testkit.Fixture(t, path(t, "old.jsonl.gz"))) {
		var pair []json.RawMessage
		var table string
		if err := json.Unmarshal(line, &pair); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(pair[0], &table); err != nil {
			t.Fatal(err)
		}
		if found[table] == nil {
			tables = append(tables, table)
		}
		found[table] = append(found[table], pair[1])
	}
	Exec(t, admin, `ALTER TABLE "out".ops_notices DROP CONSTRAINT current_notice_kind`)
	Exec(t, admin, `SET session_replication_role = replica`)
	Exec(t, admin, `DELETE FROM reg.token_context`)
	for _, table := range tables {
		var columns string
		if err := admin.QueryRow(testkit.Context(t), columnsSQL, table).Scan(&columns); err != nil {
			t.Fatal(err)
		}
		values, err := json.Marshal(found[table])
		if err != nil {
			t.Fatal(err)
		}
		Exec(t, admin, strings.NewReplacer("%s", pgx.Identifier(strings.SplitN(table, ".", 2)).Sanitize(), "%c", columns).Replace(insertRows), pgx.NamedArgs{"rows": string(values)})
	}
	Exec(t, admin, `RESET session_replication_role`)
}

func Open(t testing.TB) (*store.Store, *pgx.Conn) {
	t.Helper()
	s := testkit.Postgres(t)
	admin := testkit.Admin(t, s)
	Schema(t, admin)
	Fill(t, admin)
	return s, admin
}
