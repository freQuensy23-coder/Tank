//go:build integration || docker

package serve_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const replayScript = `psql "$TANK_DB_URL" -Atc "SELECT 'news ' || count(*) || ' as ' || current_user FROM items"`

func (w *world) file(name string, value any) string {
	w.t.Helper()
	raw, err := json.Marshal(value)
	must(w.t, err)
	path := filepath.Join(w.folder, name)
	must(w.t, os.WriteFile(path, raw, 0o600))
	return path
}

func (w *world) replayCase(calls ...any) string {
	w.t.Helper()
	gen, configured := testkit.Generation(w.t), record.Record{}
	for _, name := range []string{"thresholds", "semantics", "dependency_map", "sources"} {
		document, err := gen.YAML(name)
		must(w.t, err)
		configured[name] = document
	}
	registry, err := gen.YAML("registry")
	must(w.t, err)
	return w.file("case.json", object{
		"version": 1, "case_id": "C-1", "cutoff": "2020-03-01T12:30:00Z", "assembled_at": "2020-03-02T00:00:00Z",
		"registry": registry, "config": configured,
		"items": []any{object{
			"ref": "i1", "known_at": "2020-03-01T12:00:30Z", "source_id": "S01", "external_id": "x-i1",
			"title": "Uniswap launches a fee switch", "body": "The Uniswap fee switch is live.",
			"published_at": "2020-03-01T11:59:00Z", "published_precision": "EXACT",
		}},
		"messages": []any{object{"at": "2020-03-01T12:01:00Z", "kind": "NEW_ITEM", "item": "i1"}},
		"calls":    calls,
	})
}

func noEvent() object {
	return object{
		"is_event": false, "no_event_reason": "The text makes no claim of an event.", "statement": "No event",
		"certainty": "LOW", "certainty_reason": "No claim", "entities": []any{}, "token_ids": []any{}, "freshness": "FRESH",
		"next_milestone": nil, "event_time": object{"value": nil, "precision": "UNKNOWN", "quote": nil},
		"public_at": object{"value": "2020-03-01T11:59:00Z", "precision": "EXACT", "quote": nil, "basis": "Post"}, "checked_sources": []any{},
		"claims": []any{},
	}
}

func calibrationPacket() object {
	entry := func(id, at, title string, event any, relevant bool) object {
		return object{
			"item_id": id, "source_id": "S31", "clock": at, "relevant": relevant, "event_id": event,
			"source_item": object{"item_id": id, "source_id": "S31", "source": "Archive", "author": "Desk", "title": title, "text": title},
		}
	}
	event := func(id string) object {
		return object{
			"event_id": id, "statement": "Statement " + id, "entities": []any{object{"entity_id": "ethereum"}},
			"tokens_mentioned": []any{}, "event_state": "PROPOSED",
		}
	}
	return object{
		"dataset_id": "unit", "status": "FROZEN", "labeler": "someone", "labeled_at": clock.System{}.Now().Format(time.RFC3339),
		"routing_window_days": 3, "events": []any{event("one"), event("two")},
		"items": []any{
			entry("i1", "2026-10-05T04:00:00Z", "Ethereum upgrade", "one", true),
			entry("i2", "2026-10-05T05:00:00Z", "Ethereum upgrade again", "one", true),
			entry("i3", "2026-10-05T06:00:00Z", "Weather report", nil, false),
		},
	}
}
