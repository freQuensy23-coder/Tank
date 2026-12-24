//go:build integration

package compare

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func unpacked(t *testing.T, name string) []byte {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	packed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(packed)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func configFolder(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	if err := os.CopyFS(folder, os.DirFS("../../config")); err != nil {
		t.Fatal(err)
	}
	var frozen map[string]string
	if err := json.Unmarshal(unpacked(t, "config.json.gz"), &frozen); err != nil {
		t.Fatal(err)
	}
	for name, text := range frozen {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func deps(t *testing.T) Deps {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	gen, err := generation(t.TempDir(), configFolder(t), log)
	if err != nil {
		t.Fatal(err)
	}
	return Deps{
		Gen: gen, DatabaseURL: testkit.PostgresURL(t), ClickHouse: testkit.ClickHouse(t), Log: log, Deadline: 5 * time.Minute,
	}
}

func explained(t *testing.T, name string, fresh *Document) *Report {
	t.Helper()
	old, err := ParseDocument(unpacked(t, name+".python.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	allow, err := Accepted()
	if err != nil {
		t.Fatal(err)
	}
	findings, err := Findings()
	if err != nil {
		t.Fatal(err)
	}
	report := Compare([]Pair{{Name: name, Old: old, Fresh: fresh}}, allow, findings)
	for _, d := range report.Unexplained {
		t.Errorf("unexplained: %s %s [%s] old %s new %s", d.Kind, d.Path, d.Row, shortened(d.Old), shortened(d.New))
	}
	return report
}

func TestCasesGiveThePythonResults(t *testing.T) {
	for name, levels := range map[string][]int{"small": {5, 6, 8}, "market": {3, 4, 5, 6, 7, 8}} {
		t.Run(name, func(t *testing.T) {
			d := deps(t)
			d.Evaluations = unpacked(t, name+".evaluations.json.gz")
			document, err := Play(testkit.Context(t), unpacked(t, name+".case.json.gz"), d)
			if err != nil {
				t.Fatal(err)
			}
			report := explained(t, name, document)
			for _, level := range levels {
				if report.Rows[level] == 0 {
					t.Errorf("level %d compared nothing", level)
				}
			}
		})
	}
}

func TestRecordedBodiesGiveThePythonItemsAndRoutes(t *testing.T) {
	document, err := Intake(testkit.Context(t), unpacked(t, "intake.case.json.gz"), deps(t))
	if err != nil {
		t.Fatal(err)
	}
	report := explained(t, "intake", document)
	if report.Rows[1] == 0 || report.Rows[2] == 0 {
		t.Errorf("rows %v", report.Rows)
	}
	for _, d := range report.Accepted {
		if d.Level == 2 {
			t.Errorf("a routing decision differs: %+v", d)
		}
	}
}

func TestWrongCasesAreRefused(t *testing.T) {
	d := deps(t)
	if _, err := Intake(testkit.Context(t), []byte(`{"version":2}`), d); err == nil ||
		err.Error() != "The case of recorded bodies cannot be read" {
		t.Errorf("intake: %v", err)
	}
	if _, err := Play(testkit.Context(t), []byte(`{"version":2}`), d); err == nil {
		t.Error("a case of another version was played")
	}
	d.Evaluations = []byte(`{}`)
	if err := evaluate(NewDocument(), d.Gen, d.Evaluations); err == nil ||
		err.Error() != "The recorded evaluations cannot be read" {
		t.Errorf("evaluations: %v", err)
	}
}

func TestScratchDatabaseIsMigratedAndDropped(t *testing.T) {
	ctx, admin := testkit.Context(t), os.Getenv(postgresVariable)
	target, drop, err := Scratch(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	count := func(databaseURL, question string, args ...any) (n int) {
		t.Helper()
		conn, err := pgx.Connect(ctx, databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		if err := conn.QueryRow(ctx, question, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(target, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'tank'"); n == 0 {
		t.Error("the scratch database has no tables")
	}
	config, err := pgx.ParseConfig(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(config.Database, scratchPrefix) {
		t.Errorf("name %s", config.Database)
	}
	if err := drop(); err != nil {
		t.Fatal(err)
	}
	if n := count(admin, "SELECT count(*) FROM pg_database WHERE datname = $1", config.Database); n != 0 {
		t.Error("the scratch database was not dropped")
	}
}

func TestCommandPlaysACase(t *testing.T) {
	folder := t.TempDir()
	given, target := filepath.Join(folder, "case.json"), filepath.Join(folder, "go.json")
	recorded := filepath.Join(folder, "evaluations.json")
	for path, name := range map[string]string{given: "small.case.json.gz", recorded: "small.evaluations.json.gz"} {
		if err := os.WriteFile(path, unpacked(t, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, problems bytes.Buffer
	args := []string{"run", given, target, "--config", configFolder(t), "--evaluations", recorded}
	if code := Main(testkit.Context(t), args, &out, &problems); code != 0 {
		t.Fatalf("code %d: %s", code, &problems)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	document, err := ParseDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	explained(t, "small", document)
}
