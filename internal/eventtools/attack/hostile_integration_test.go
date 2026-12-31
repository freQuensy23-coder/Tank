//go:build integration

package attack_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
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
		bases := []string{string(first.Raw)}
		if tool == "decide" {
			bases = append(bases, sameStory(bound))
		}
		var found []any
		for _, base := range bases {
			var given any
			must(t, json.Unmarshal([]byte(base), &given))
			variants(given, func(changed any) any { return changed }, &found)
		}
		for n, changed := range found {
			raw, err := json.Marshal(changed)
			must(t, err)
			call := w.about(first.ItemID, first.SessionID, tool, string(raw))
			call.NewsKey = contracts.KeyItem(first.ItemID, n)
			if result := w.dispatch(call); result.Status == rows.ToolError {
				t.Errorf("%s\n%s", raw[:min(len(raw), 600)], result.Text)
			}
		}
	})
}
