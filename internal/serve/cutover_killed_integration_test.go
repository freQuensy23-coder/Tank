//go:build integration

package serve_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const returnedRows = `SELECT (SELECT md5(string_agg(j::text, '|' ORDER BY j.storage_key COLLATE "C")) FROM ops.jobs j) || ' ' ||
  (SELECT md5(string_agg(d::text, '|' ORDER BY d.storage_key COLLATE "C")) FROM out.deliveries d) || ' ' ||
  (SELECT md5(string_agg(m::text, '|' ORDER BY m.storage_key COLLATE "C")) FROM ops.telegram_messages m) || ' ' ||
  (SELECT md5(string_agg(q::text, '|' ORDER BY q.storage_key COLLATE "C")) FROM out.user_questions q) || ' ' ||
  (SELECT md5(string_agg(c::text, '|' ORDER BY c.storage_key COLLATE "C")) FROM out.ops_cards c)`

func (w *world) killed(after time.Duration, args ...string) bool {
	w.t.Helper()
	made := w.command(args...)
	var told strings.Builder
	made.Stderr = &told
	must(w.t, made.Start())
	timer := time.AfterFunc(after, func() { _ = made.Process.Kill() })
	defer timer.Stop()
	_ = made.Wait()
	if code := made.ProcessState.ExitCode(); code > 0 && !strings.Contains(told.String(), "holds the lock") {
		w.t.Fatalf("%v ended with %d: %s", args, code, told.String())
	}
	return !made.ProcessState.Success()
}

func TestACutoverKilledAtAnyMomentIsRunAgain(t *testing.T) {
	s, admin := olddb.Open(t)
	converted := convertedMarket(t)
	w := newWorld(t, s.Pool().Config().ConnString(), os.Getenv("CLICKHOUSE_TEST_URL"), converted.Database())
	s.Close()
	w.database.Close()
	must(t, os.WriteFile(filepath.Join(w.folder, "config", "delivery.yaml"), []byte("version: test\nalerts_chat_id: -1001\nops_chat_id: -1002\n"), 0o600))
	command := func(name string) []string {
		return []string{"cutover", name, "--chat", "mock=-2001", "--chat", "mock-alerts=-2002"}
	}
	value := func(sql string) string {
		t.Helper()
		found, err := admin.Query(testkit.Context(t), sql)
		must(t, err)
		text, err := pgx.CollectExactlyOneRow(found, pgx.RowTo[string])
		must(t, err)
		return text
	}
	state := filepath.Join(w.folder, "data", "cutover.json")

	kills := 0
	for wait := 100 * time.Millisecond; w.killed(wait, command("pg")...); wait += 100 * time.Millisecond {
		kills++
	}
	t.Logf("pg was killed %d times", kills)
	for table, added := range w.told(0, command("pg")...)["inserted"].(map[string]any) {
		if added.(float64) != 0 {
			t.Errorf("a finished conversion inserted %v rows in %s again", added, table)
		}
	}
	w.told(0, command("verify")...)

	marked, err := os.ReadFile(state)
	must(t, err)
	kills = 0
	for wait := 100 * time.Millisecond; w.killed(wait, command("back")...); wait += 100 * time.Millisecond {
		kills++
		if _, err := os.Stat(state); os.IsNotExist(err) {
			break
		}
	}
	t.Logf("back was killed %d times", kills)
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("the way back left its state: %v", err)
	}
	once := value(returnedRows)
	must(t, os.WriteFile(state, []byte(strings.Replace(string(marked), "{", `{"back_at": "2026-12-24T01:45:00Z",`, 1)), 0o600))
	w.told(0, command("back")...)
	if twice := value(returnedRows); twice != once {
		t.Errorf("the second way back changed rows: %s, before %s", twice, once)
	}
	w.sound()
}
