package review

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

func TestNewNeedsItsParts(t *testing.T) {
	if _, err := New(nil); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Fatalf("got %v", err)
	}
}

func TestParseCursor(t *testing.T) {
	want := Cursor{At: time.Date(2026, 10, 1, 0, 0, 0, 123456000, time.UTC), DecisionID: "DEC-EVT-7-12"}
	text, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != `["2026-10-01T00:00:00.123456Z","DEC-EVT-7-12"]` {
		t.Fatalf("got %s", text)
	}
	cursor, err := ParseCursor(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if cursor != want {
		t.Fatalf("got %+v, want %+v", cursor, want)
	}
	for _, text := range []string{
		"", "{}", "null", `["2026-10-01T00:00:00Z"]`, `["2026-10-01T00:00:00Z", 1]`, `["soon", "D1"]`,
		`["2026-10-01T00:00:00Z", ""]`, `["2026-10-01T00:00:00Z", "D1", "D1"]`,
	} {
		_, err := ParseCursor(text)
		if fault.KindOf(err) != string(UsageError) ||
			err.Error() != "expects next_after of the previous page: a JSON [time, decision_id] pair" {
			t.Fatalf("%s: got %v", text, err)
		}
	}
}
