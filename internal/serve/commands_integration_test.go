//go:build integration

package serve_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	market "github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) told(want int, args ...string) object {
	w.t.Helper()
	text, code := w.output(args...)
	if code != want {
		w.t.Fatalf("%s: exit %d, want %d\n%s", args[0], code, want, text)
	}
	from := strings.IndexByte(text, '{')
	if from < 0 {
		w.t.Fatalf("%s printed no object: %s", args[0], text)
	}
	var shown object
	if err := json.NewDecoder(strings.NewReader(text[from:])).Decode(&shown); err != nil {
		w.t.Fatalf("%s: %v\n%s", args[0], err, text)
	}
	return shown
}

func (w *world) exec(sql string) {
	w.t.Helper()
	_, err := w.database.Exec(testkit.Context(w.t), sql)
	must(w.t, err)
}

func TestAWrongCallIsAUsageError(t *testing.T) {
	w := &world{t: t, folder: t.TempDir(), settings: map[string]string{
		childVariable: "127.0.0.1:1", "PATH": os.Getenv("PATH"), "HOME": t.TempDir(),
	}}
	for args, want := range map[string]string{
		"":                                           "Usage:",
		"nothing":                                    "No such command 'nothing'.",
		"review":                                     "Usage:",
		"review nothing":                             "No such command 'nothing'.",
		"review show":                                "Missing argument 'EVENT_ID'.",
		"review list extra":                          "Got unexpected extra argument (extra)",
		"review list --limit 0":                      "Invalid value for '--limit': 0 is not in the range 1<=x<=",
		"review list --after x":                      "Invalid value: ",
		"review list --since never":                  "Invalid value for '--since': ",
		"review metrics --since 2026-01-01":          "Missing option '--until'.",
		"review label EVT-1 MISS":                    "Missing option '--reviewer'.",
		"review label EVT-1 GOOD":                    "Invalid value for 'LABEL': 'GOOD' is not one of ",
		"review label EVT-1 MISS --reviewer":         "flag needs an argument",
		"review label EVT-1 MISS --reviewer a":       "MISS requires --miss-reason",
		"reanalyse --limit 0":                        "Invalid value for '--limit': 0 is not in the range 1<=x<=10000.",
		"sources recapture S01":                      "Missing argument 'EXTERNAL_IDS...'.",
		"token-context import a nowhere.md":          "File 'nowhere.md' does not exist.",
		"replay case.json":                           "Missing option '--database-url'.",
		"replay case.json --database-url x --mode y": "Invalid value for '--mode': 'y' is not one of 'fresh-session', 'captured-tools'.",
		"calibrate nowhere.json --output-dir x":      "File 'nowhere.json' does not exist.",
		"sessions import":                            "Missing option '--from'.",
		"cutover check --chat ops":                   "--chat takes NAME=ID, not ops",
		"serve --wait":                               "unknown flag: --wait",
	} {
		if text, code := w.output(strings.Fields(args)...); code != 2 || !strings.Contains(text, want) {
			t.Errorf("tank %s: exit %d\n%s", args, code, text)
		}
	}
	if text, code := w.output("--help"); code != 0 || !strings.Contains(text, "healthcheck") {
		t.Errorf("help: exit %d\n%s", code, text)
	}
	if text, code := w.output("db", "script"); code != 0 || !strings.Contains(text, "CREATE TABLE tank.items") {
		t.Errorf("db script: exit %d, %d bytes", code, len(text))
	}
}

func TestTheOperatorReadsAndCorrects(t *testing.T) {
	w := newSharedWorld(t)
	w.publish(company, "Uniswap launches a fee switch", "Uniswap launches a fee switch.")
	probed := w.told(0, "sources", "check", "--probe")
	if text, _ := json.Marshal(probed); !strings.Contains(string(text), "S21") {
		t.Errorf("sources check: %s", text)
	}
	if text, code := w.output("sources", "check", "--accounts"); code != 0 || !strings.Contains(text, `"identity_status": "REQUIRES_OWNER_EVIDENCE"`) ||
		w.called("publish.twitter.com") == 0 {
		t.Errorf("sources check --accounts: %d %s", code, text)
	}
	w.told(0, "sources", "read-report")
	w.told(0, "sources", "recapture", "S21", "https://"+company+"/news/fee")
	w.told(0, "coverage")

	sheet := filepath.Join(w.folder, "uni.md")
	must(t, os.WriteFile(sheet, []byte("# Uniswap\n"), 0o600))
	if made := w.told(0, "token-context", "import", "uniswap:UNI", sheet); made["revision"] != 1.0 {
		t.Errorf("import: %v", made)
	}
	if text, code := w.output("token-context", "status"); code != 0 || !strings.Contains(text, `"uniswap:UNI"`) {
		t.Errorf("status: %d %s", code, text)
	}

	w.exec(`INSERT INTO items (item_id, source_id, external_id, title, body, content_hash, observed_at, status,
outcome, attempts, next_attempt_at) VALUES ('ITM-1', 'S21', 'one', 'Fee switch', 'Text', 'hash', now(), 'FAILED', 'AGENT_INCOMPLETE', 0, now())`)
	if listed := w.told(0, "reanalyse"); listed["count"] != 1.0 || listed["apply"] != false {
		t.Errorf("dry run: %v", listed)
	}
	w.is("FAILED", `SELECT status FROM items`)
	if listed := w.told(0, "reanalyse", "--apply"); listed["count"] != 1.0 {
		t.Errorf("reanalyse: %v", listed)
	}
	w.is("NEW", `SELECT status FROM items`)

	w.exec(`INSERT INTO events (event_id, statement, token_ids, entities, lifecycle, stage, stage_verified, certainty,
known_at, last_news_at) VALUES ('EVT-1', 'Fee switch', '{uniswap:UNI}', '[]', 'OPEN', 'LIVE', true, 'HIGH', now(), now())`)
	w.told(0, "review", "list")
	w.told(0, "review", "show", "EVT-1")
	w.told(0, "review", "metrics", "--since", "2026-01-01T00:00:00Z", "--until", "2026-12-31T00:00:00Z")
	w.told(0, "review", "label", "EVT-1", "MISS", "--miss-reason", "LATE", "--reviewer", "someone")
	w.is("MISS", `SELECT reviews -> 0 ->> 'label' FROM events`)
	if text, code := w.output("reaction", "EVT-1"); code > 1 || strings.Contains(text, "panic") {
		t.Errorf("reaction: %d %s", code, text)
	}
	if text, code := w.output("reaction", "EVT-9"); code != 1 || !strings.Contains(text, "Error: ") {
		t.Errorf("reaction of an unknown event: %d %s", code, text)
	}
	w.sound()
}

func convertedMarket(t *testing.T) *market.Client {
	t.Helper()
	ctx := testkit.Context(t)
	db := testkit.ClickHouse(t)
	exec := func(query string) {
		t.Helper()
		must(t, db.Exec(ctx, query, nil))
	}
	for _, name := range []string{"klines_1m", "flow_bars_1m", "book_summaries", "readings", "liq_obs", "trades"} {
		exec("DROP TABLE mkt." + name + " SYNC")
	}
	for _, c := range golden.Load(t, filepath.Join(testkit.RepoRoot(t), "internal/cutover/ch/testdata/golden/schema.jsonl.gz")) {
		if c.Name != "ddl" {
			continue
		}
		var statements []string
		must(t, json.Unmarshal(c.Out, &statements))
		for _, statement := range statements {
			exec(statement)
		}
	}
	exec(`INSERT INTO mkt.klines_1m (storage_key, instrument_id, token_id, interval_s, open_time, o, h, l, c, volume_native, complete, recorded_at, _version)
VALUES ('one', 'okx:spot:ONDO', 'ondo:ONDO', 60, '2026-12-01 10:00:00', '1.5', '2', '1', '1.75', '7', true, '2026-12-01 10:01:01', 1)`)
	t.Cleanup(func() {
		admin, err := market.New(os.Getenv("CLICKHOUSE_TEST_URL"), nil, nil, db.Database()+"_old")
		must(t, err)
		defer admin.Close()
		must(t, admin.Exec(context.Background(), "DROP DATABASE IF EXISTS mkt SYNC", nil))
	})
	c, err := ch.New(ch.Deps{ClickHouse: db, Clock: clock.System{}, Retention: func(context.Context, *market.Client) error { return nil }})
	must(t, err)
	_, err = c.Convert(ctx)
	must(t, err)
	return db
}

func TestTheOldDatabaseIsConvertedByCommands(t *testing.T) {
	s, admin := olddb.Open(t)
	converted := convertedMarket(t)
	w := newWorld(t, s.Pool().Config().ConnString(), os.Getenv("CLICKHOUSE_TEST_URL"), converted.Database())
	s.Close()
	w.database.Close()
	events := func() (n int) {
		must(t, admin.QueryRow(testkit.Context(t), `SELECT count(*) FROM tank.events`).Scan(&n))
		return n
	}
	chats := []string{"--chat", "mock=-2001", "--chat", "mock-alerts=-2002"}
	w.told(0, append([]string{"cutover", "check"}, chats...)...)
	if events() != 0 {
		t.Error("the check wrote events")
	}
	w.told(0, append([]string{"cutover", "pg"}, chats...)...)
	if events() == 0 {
		t.Error("no event was converted")
	}
	verified := w.told(0, append([]string{"cutover", "verify"}, chats...)...)
	for _, part := range []string{"postgres", "clickhouse"} {
		if report, _ := verified[part].(object); len(report) == 0 {
			t.Errorf("verify printed no report of %s: %v", part, verified)
		}
	}
	must(t, converted.Exec(testkit.Context(t), "TRUNCATE TABLE mkt.klines_1m", nil))
	if text, code := w.output(append([]string{"cutover", "verify"}, chats...)...); code != 1 || !strings.Contains(text, `"clickhouse"`) {
		t.Errorf("verify without the candles: %d %s", code, text)
	}
	w.told(0, append([]string{"cutover", "back"}, chats...)...)
	if text, code := w.output("cutover", "ch", "--revert"); code > 1 || strings.Contains(text, "panic") {
		t.Errorf("revert: %d %s", code, text)
	}

	empty := filepath.Join(w.folder, "export")
	must(t, os.Mkdir(empty, 0o700))
	if text, code := w.output("sessions", "import", "--from", empty); code != 1 || !strings.Contains(text, "the export is not finished") {
		t.Errorf("sessions import: %d %s", code, text)
	}
}

func TestAReplayReproducesItsOwnBundle(t *testing.T) {
	w := newSharedWorld(t)
	path := w.replayCase(object{
		"n": 1, "at": "2020-03-01T12:01:00Z", "tool": "record_event", "arguments": noEvent(), "status": "OK", "result": object{},
	})
	first := w.told(0, "replay", path, "--mode", "captured-tools", "--database-url", testkit.PostgresURL(t))
	if first["status"] != "COMPLETED" {
		t.Fatalf("%v", first)
	}
	saved, _ := first["saved_to"].(string)
	sum := filepath.Base(filepath.Dir(saved))
	if again := w.told(0, "replay", sum, "--mode", "captured-tools", "--database-url", testkit.PostgresURL(t)); again["reproduced"] != true {
		t.Errorf("%s: %v", saved, again)
	}
	if text, code := w.output("replay", path, "--database-url", w.settings["TANK_DATABASE_URL"]); code != 1 || !strings.Contains(text, "Error: ") {
		t.Errorf("a replay on the service database: %d %s", code, text)
	}
	if n := w.called(codexHost) + w.called("api.telegram.org"); n != 0 {
		t.Errorf("a captured replay made %d outside calls", n)
	}
	w.is("0", `SELECT count(*) FROM items`)
}

func TestCalibrationRepeatsWithoutAskingAgain(t *testing.T) {
	w := newSharedWorld(t)
	path, folder := w.file("packet.json", calibrationPacket()), filepath.Join(w.folder, "calibration")
	w.told(0, "calibrate", path, "--output-dir", folder)
	asked := w.called("classify:relevant")
	if asked == 0 || w.called("classify:same_event") == 0 {
		t.Error("Decision-1 was not asked")
	}
	w.told(0, "calibrate", path, "--output-dir", folder)
	if again := w.called("classify:relevant"); again != asked {
		t.Errorf("the second run asked %d questions again", again-asked)
	}
	w.sound()
}
