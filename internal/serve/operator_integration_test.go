//go:build integration

package serve_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func inside(value any, path ...any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			document, _ := value.(object)
			value = document[step]
		case int:
			list, _ := value.([]any)
			if step >= len(list) {
				return nil
			}
			value = list[step]
		}
	}
	return value
}

func TestTheReviewCommandsPageThroughCardsAndPickOneVersion(t *testing.T) {
	w := newSharedWorld(t)
	w.exec(`INSERT INTO events (event_id, statement, token_ids, entities, lifecycle, stage, stage_verified, certainty,
known_at, last_news_at) SELECT id, 'Fee switch', '{uniswap:UNI}', '[]', 'OPEN', 'LIVE', true, 'HIGH', '2026-12-01', '2026-12-01'
FROM unnest(ARRAY['EVT-1', 'EVT-2']) id`)
	w.exec(`INSERT INTO cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
SELECT id, version, 'UPDATE', 'MAJOR', '{uniswap:UNI}', '{}', '{}', '{}', false, 'b', '2026-12-01 10:00:00.123456+00'
FROM unnest(ARRAY['EVT-1', 'EVT-2']) id, generate_series(1, 2) version`)
	var seen []string
	args := []string{"review", "list", "--limit", "1"}
	for range 4 {
		shown := w.told(0, args...)
		card := inside(shown, "cards", 0)
		seen = append(seen, fmt.Sprint(inside(card, "event_id"), ":", inside(card, "version")))
		next := inside(shown, "pagination", "next_after")
		if next == nil {
			break
		}
		after, err := json.Marshal(next)
		must(t, err)
		args = []string{"review", "list", "--limit", "1", "--after", string(after)}
	}
	slices.Sort(seen)
	if !slices.Equal(seen, []string{"EVT-1:1", "EVT-1:2", "EVT-2:1", "EVT-2:2"}) {
		t.Errorf("pages: %v", seen)
	}
	one := w.told(0, "review", "show", "EVT-1", "--version", "2")
	if versions, _ := inside(one, "versions").([]any); len(versions) != 1 || inside(versions, 0, "card", "version") != 2.0 {
		t.Errorf("version 2: %v", one)
	}
	w.sound()
}

func TestTheReanalyseCommandTakesOnlyTheNamedItems(t *testing.T) {
	w := newSharedWorld(t)
	w.exec(`INSERT INTO items (item_id, source_id, external_id, title, body, content_hash, observed_at, status, outcome, attempts, next_attempt_at)
SELECT 'ITM-' || n, 'S21', n::text, 'Fee switch', 'Text', 'hash' || n, now(), 'FAILED', 'AGENT_INCOMPLETE', 0, now() FROM generate_series(1, 3) n`)
	listed := w.told(0, "reanalyse", "--apply", "--item-id", "ITM-2", "--item-id", "ITM-9")
	if listed["count"] != 1.0 || inside(listed, "items", 0, "item_id") != "ITM-2" || inside(listed, "items", 0, "queued") != true {
		t.Errorf("listed: %v", listed)
	}
	w.is("ITM-2", `SELECT string_agg(item_id, ',') FROM items WHERE status = 'NEW'`)
	w.sound()
}
