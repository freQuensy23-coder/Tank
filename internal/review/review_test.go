package review

import (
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
	cursor, err := ParseCursor(`["2026-10-01T00:00:00.123456Z", "EVT:7:12"]`)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Cursor{time.Date(2026, 10, 1, 0, 0, 0, 123456000, time.UTC), "EVT:7", 12}); *cursor != want {
		t.Fatalf("got %+v, want %+v", *cursor, want)
	}
	for _, text := range []string{
		"", "{}", "null", `["2026-10-01T00:00:00Z"]`, `["2026-10-01T00:00:00Z", 1]`, `["2026-10-01T00:00:00Z", "E1"]`, `["soon", "E1:1"]`,
		`["2026-10-01T00:00:00Z", "E1:x"]`, `["2026-10-01T00:00:00Z", ":1"]`, `["2026-10-01T00:00:00Z", "E1:1", "E1:1"]`,
	} {
		_, err := ParseCursor(text)
		if fault.KindOf(err) != string(UsageError) || err.Error() != "expects next_after of the previous page: a JSON [time, key] pair" {
			t.Fatalf("%s: got %v", text, err)
		}
	}
}
