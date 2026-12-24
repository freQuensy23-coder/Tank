//go:build integration

package attack_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func hostile() []any {
	return []any{
		"a\x00b", "\u202e\ufeff", strings.Repeat("x", 300_000), "", " ", "'; DROP TABLE tank.events; --", "%s %n {}", "<b>&",
		json.Number("1e400"), json.Number("-1"), json.Number("99999999999999999999999999"), nil, true, []any{}, map[string]any{},
		"9999-12-31T23:59:59Z", "0001-01-01T00:00:00Z", "2026-13-45", "EVT-00000000000000000000000001", "../../etc/passwd",
	}
}

func variants(value any, replace func(any) any, found *[]any) {
	switch given := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(given)) {
			variants(given[key], func(changed any) any {
				copied := maps.Clone(given)
				copied[key] = changed
				return replace(copied)
			}, found)
		}
	case []any:
		for i := range given {
			variants(given[i], func(changed any) any {
				copied := slices.Clone(given)
				copied[i] = changed
				return replace(copied)
			}, found)
		}
	}
	for _, bad := range hostile() {
		*found = append(*found, replace(bad))
	}
}

func TestHostileArgumentsAreRefusedAndNeverAnError(t *testing.T) {
	eachTool(t, func(t *testing.T, tool string) {
		w, first := ready(t, tool)
		var given any
		must(t, json.Unmarshal(first.Raw, &given))
		var found []any
		variants(given, func(changed any) any { return changed }, &found)
		for _, changed := range found {
			raw, err := json.Marshal(changed)
			must(t, err)
			result := w.dispatch(w.call(first.SessionID, tool, string(raw), first.ItemID))
			if result.Status == rows.ToolError {
				t.Errorf("%s\n%s", raw[:min(len(raw), 600)], result.Text)
			}
			if tool == "record_event" {
				w.exec(`UPDATE tank.agent_sessions SET event_id = NULL WHERE session_id = $1`, first.SessionID)
			}
		}
	})
}
