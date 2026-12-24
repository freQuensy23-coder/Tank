//go:build integration

package pg

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var newTables = []string{
	"tank.events", "tank.event_items", "tank.items", "tank.agent_sessions", "tank.agent_messages", "tank.cards", "tank.calls",
	"tank.watches", "tank.token_analyses", "tank.token_sheets", "tank.telegram_messages", "tank.capture_targets",
	"tank.supply_obs", "tank.feeds",
}

func converter(t *testing.T, s *store.Store) *Converter {
	t.Helper()
	c, err := New(Deps{
		Store: s, Sources: olddb.Sources(t), Now: olddb.Now(), Build: "test",
		Chats: Chats{Alerts: olddb.Alerts, Ops: olddb.Ops, Names: olddb.Names()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func opened(t *testing.T) (*Converter, *store.Store, *pgx.Conn) {
	t.Helper()
	s, admin := olddb.Open(t)
	return converter(t, s), s, admin
}

func converted(t *testing.T) (*Converter, *store.Store, *pgx.Conn) {
	t.Helper()
	c, s, admin := opened(t)
	convert(t, c)
	return c, s, admin
}

func convert(t *testing.T, c *Converter) Report {
	t.Helper()
	report, err := c.Convert(testkit.Context(t))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func empty(t *testing.T, admin *pgx.Conn) {
	t.Helper()
	olddb.Exec(t, admin, "TRUNCATE "+strings.Join(newTables, ", ")+" RESTART IDENTITY CASCADE")
}

func texts(t *testing.T, admin *pgx.Conn, sql string, args ...any) []string {
	t.Helper()
	found, err := admin.Query(testkit.Context(t), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	lines, err := pgx.CollectRows(found, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return lines
}

func contents(t *testing.T, admin *pgx.Conn, tables ...string) string {
	t.Helper()
	var all []string
	for _, table := range tables {
		all = append(all, table)
		all = append(all, texts(t, admin, "SELECT to_jsonb(t)::text FROM "+table+" t ORDER BY 1")...)
	}
	return strings.Join(all, "\n")
}

func faults(t *testing.T, c *Converter) []Fault {
	t.Helper()
	result, err := c.Verify(testkit.Context(t))
	if err != nil {
		t.Fatal(err)
	}
	return result.Faults
}

func firstDifference(a, b string) string {
	left, right := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(left), len(right)) {
		if left[i] != right[i] {
			return "\n- " + left[i] + "\n+ " + right[i]
		}
	}
	return "one has more rows"
}
