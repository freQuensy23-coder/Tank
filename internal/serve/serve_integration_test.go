//go:build integration

package serve_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func newSharedWorld(t *testing.T) *world {
	t.Helper()
	return newWorld(t, testkit.PostgresURL(t), os.Getenv("CLICKHOUSE_TEST_URL"), testkit.ClickHouse(t).Database())
}

func (p *process) refused(want string) {
	p.w.t.Helper()
	p.w.until("the end of the service", p.ended)
	text, err := os.ReadFile(p.log)
	must(p.w.t, err)
	if code := p.run.ProcessState.ExitCode(); code != 1 || !strings.Contains(string(text), want) {
		p.w.t.Errorf("exit %d without %q", code, want)
	}
}

func TestOneServiceAtATime(t *testing.T) {
	w := newSharedWorld(t)
	first := w.start("--hold")
	w.until("the lock", w.running)
	if text, code := w.output("healthcheck"); code != 0 {
		t.Errorf("healthcheck: %d %s", code, text)
	}
	w.start("--hold").refused("Error: Another tank process holds the lock tank:serve; stop it first")
	first.stop()
	if text, code := w.output("healthcheck"); code != 1 || !strings.Contains(text, "No tank serve process holds the lock tank:serve") {
		t.Errorf("healthcheck after the stop: %d %s", code, text)
	}
}

func TestALostLockStopsTheService(t *testing.T) {
	w := newSharedWorld(t)
	p := w.start()
	w.until("the first read of the feeds", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	ctx := testkit.Context(t)
	admin, err := pgx.Connect(ctx, os.Getenv("TANK_TEST_DATABASE_URL"))
	must(t, err)
	defer func() { _ = admin.Close(ctx) }()
	var ended int
	must(t, admin.QueryRow(ctx, `SELECT count(pg_terminate_backend(pid)) FROM pg_locks
WHERE locktype = 'advisory' AND granted AND database = (SELECT oid FROM pg_database WHERE datname = $1)`,
		w.database.Config().ConnConfig.Database).Scan(&ended))
	if ended != 1 {
		t.Fatalf("%d connections held the lock", ended)
	}
	p.refused("Error: The lock tank:serve was lost")
	w.start("--hold").stopSoon()
}

func (p *process) stopSoon() {
	p.w.t.Helper()
	p.w.until("the lock", p.w.running)
	p.w.until("the first log line", func() bool {
		text, _ := os.ReadFile(p.log)
		return strings.Count(string(text), "Tank is starting") > 1
	})
	p.stop()
}

func TestTheServiceRefusesWhatIsNotReady(t *testing.T) {
	w := newSharedWorld(t)
	for name, want := range map[string]string{
		"TANK_TELEGRAM_TOKEN": "Error: Missing required service settings: telegram_token",
		"TANK_CLICKHOUSE_URL": "Error: Missing required service settings: clickhouse_url",
	} {
		kept := w.settings[name]
		delete(w.settings, name)
		w.start().refused(want)
		w.settings[name] = kept
	}
	w.settings["TANK_DATABASE_URL"] = testkit.EmptyPostgresURL(t)
	w.start().refused("Error: ")
	if w.called("getUpdates")+w.called(codexHost) != 0 {
		t.Error("a refused start asked Telegram or the model")
	}
}
