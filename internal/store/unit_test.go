package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func TestOnlyATroubleOfTheServerIsAnOutage(t *testing.T) {
	for code, want := range map[string][2]bool{
		"53100": {true, false}, "53200": {true, false}, "58030": {true, false}, "57P01": {true, false}, "08006": {true, false},
		"53300": {true, false}, "23514": {false, true}, "23505": {false, true}, "22P02": {false, true}, "40P01": {false, false},
		"42P01": {false, false},
	} {
		err := store.Classify(t.Context(), &pgconn.PgError{Code: code})
		if got := [2]bool{store.Outage(err), store.Refused(err)}; got != want {
			t.Errorf("%s gives %v, want %v", code, got, want)
		}
	}
	if store.Outage(nil) || store.Refused(nil) {
		t.Error("no error is an outage or a refusal")
	}
}

func TestCleanTextRemovesWhatPostgresRefuses(t *testing.T) {
	for input, want := range map[string]string{
		"":                           "",
		"plain \uFFFD €😀":            "plain \uFFFD €😀",
		"\x00a\x00":                  "a",
		"a\xed\xa0\x80\xed\xbf\xbfb": "ab",
		"\xffa\xc3":                  "\uFFFDa\uFFFD",
		"\xed\xa0":                   "\uFFFD\uFFFD",
	} {
		if got := store.CleanText(input); got != want {
			t.Errorf("%q gives %q, want %q", input, got, want)
		}
	}
}

func TestCleanJSONKeepsEverythingElse(t *testing.T) {
	for input, want := range map[string]string{
		`{"a":14400.0}`:        `{"a":14400.0}`,
		`"\u0000a\u0000"`:      `"a"`,
		`"\\u0000\n\""`:        `"\\u0000\n\""`,
		`"\\\u0000"`:           `"\\"`,
		`"\ud83d\ude00"`:       `"\ud83d\ude00"`,
		`"\ud83d\u0041\ude00"`: `"\u0041"`,
		`"\ud83d\ud83d\ude00"`: `"\ud83d\ude00"`,
		`"\uD800\uDC00\u20ac"`: `"\uD800\uDC00\u20ac"`,
	} {
		got := store.CleanJSON([]byte(input))
		if string(got) != want || !json.Valid(got) {
			t.Errorf("%s gives %s, want %s", input, got, want)
		}
	}
}

func TestMigrationScriptHoldsWhatIsMissing(t *testing.T) {
	known := store.Versions()
	if len(known) == 0 || known[0] != "0001_baseline" {
		t.Fatalf("versions %v", known)
	}
	script, err := store.MigrationScript(nil)
	if err != nil || !strings.Contains(script, "CREATE SCHEMA tank;") ||
		!strings.Contains(script, "INSERT INTO tank.schema_migrations (version) VALUES ('0001_baseline');") {
		t.Fatal(err)
	}
	if script, err := store.MigrationScript(known); err != nil || script != "" {
		t.Fatalf("%q %v", script, err)
	}
	if _, err := store.MigrationScript([]string{"9999_future"}); fault.KindOf(err) != "RuntimeError" {
		t.Fatal(err)
	}
}
