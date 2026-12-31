//go:build integration

package serve_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		"":                                  "Usage:",
		"nothing":                           "No such command 'nothing'.",
		"review":                            "Usage:",
		"review nothing":                    "No such command 'nothing'.",
		"review list extra":                 "Got unexpected extra argument (extra)",
		"review list --limit 0":             "Invalid value for '--limit': 0 is not in the range 1<=x<=",
		"review list --after x":             "Invalid value: ",
		"review list --since never":         "Invalid value for '--since': ",
		"reanalyse --limit 0":               "Invalid value for '--limit': 0 is not in the range 1<=x<=10000.",
		"sources recapture S01":             "Missing argument 'EXTERNAL_IDS...'.",
		"token-context import a nowhere.md": "File 'nowhere.md' does not exist.",
		"replay case.json":                  "Missing option '--database-url'.",
		"replay case.json --database-url x --mode y": "Invalid value for '--mode': 'y' is not one of 'fresh-session', 'captured-tools'.",
		"calibrate nowhere.json --output-dir x":      "File 'nowhere.json' does not exist.",
		"dry-run nothing":                            "No such command 'nothing'.",
		"dry-run route":                              "Missing option '--server-url'.",
		"dry-run decide --parallel 0":                "Invalid value for '--parallel': 0 is not in the range 1<=x<=16.",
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

	w.exec(`INSERT INTO events (event_id, statement, token_ids, entities, lifecycle, known_at, last_news_at) VALUES ('EVT-1', 'Fee switch', '{uniswap:UNI}', '[]', 'OPEN', now(), now())`)
	w.told(0, "review", "list")
	w.told(0, "review", "list", "--event-id", "EVT-1", "--sent")
	w.sound()
}

func TestAReplayReproducesItsOwnBundle(t *testing.T) {
	w := newSharedWorld(t)
	path := w.replayCase(object{
		"n": 1, "at": "2020-03-01T12:01:00Z", "tool": "decide", "arguments": silentDecision(), "status": "OK", "result": object{},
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
