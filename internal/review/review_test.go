package review

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestNewNeedsItsParts(t *testing.T) {
	if _, err := New(Deps{}); fault.KindOf(err) != string(fault.ConfigurationError) {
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

func TestParseChecksRefusals(t *testing.T) {
	const identity = "each check requires event_id and, for a card, an integer version"
	for text, want := range map[string]string{
		`{`: "Invalid review checks JSON: JSONDecodeError",
		`[{"version": 1, "reviewer": "a", "reason": "b"}]`:                      identity,
		`[{"event_id": 5, "reviewer": "a", "reason": "b"}]`:                     identity,
		`[{"event_id": "E", "version": "1", "reviewer": "a", "reason": "b"}]`:   identity,
		`[{"event_id": "E", "version": 1.0, "reviewer": "a", "reason": "b"}]`:   identity,
		`[{"event_id": "E", "version": true, "reviewer": "a", "reason": "b"}]`:  identity,
		`[{"event_id": "E", "version": null, "reviewer": "a", "reason": "b"}]`:  identity,
		`[{"event_id": "E", "alert_id": "A", "reviewer": "a", "reason": "b"}]`:  "unknown check or non-boolean value",
		`[{"event_id": "E", "version": 1, "state_overstated": 1, "reason": 1}]`: "unknown check or non-boolean value",
	} {
		if _, err := ParseChecks([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", text, err, want)
		}
	}
	if _, err := ParseChecks([]byte("null")); err != nil {
		t.Fatal(err)
	}
}

func TestAMissingAnalysisLeavesTheCardUnverified(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	sent := now.Add(-time.Hour)
	card := ledgerCard{
		EventID: "E1", Version: 1, Class: "MAJOR", AnalysisIDs: []string{"gone"}, Delivered: true, SentAt: &sent,
		Evidence: []byte(`{"event": {"known_to_us_at": "2026-12-23T22:59:00Z"}, "decisions": {"T": {"analysis_id": "gone"}}}`),
		Reviews:  []rows.Review{{Label: "CATCH", At: "2026-12-23T00:00:00Z"}, {Label: "NOISE", At: "2026-12-23T00:00:00Z"}},
	}
	checks, err := ParseChecks([]byte(`[{"event_id": "E1", "version": 1, "reviewer": "a", "reason": "b", "reproducible_verdict": true}]`))
	if err != nil {
		t.Fatal(err)
	}
	found, err := metricsOf(ledger{cards: []ledgerCard{card}}, checks, sent, now, now)
	if err != nil {
		t.Fatal(err)
	}
	metrics, _ := found.Get("metrics")
	for name, want := range map[string]string{
		"S2": "UNVERIFIED", "S6": "UNVERIFIED", "S8_low_material": "PASS", "S8_major_noise": "FAIL", "S9": "FAIL",
	} {
		metric, _ := metrics.(record.Object).Get(name)
		if status, _ := metric.(record.Object).Get("status"); status != want {
			t.Errorf("%s: got %v, want %s", name, status, want)
		}
	}
}
