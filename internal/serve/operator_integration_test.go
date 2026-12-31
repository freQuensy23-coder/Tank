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

func TestTheReviewCommandPagesThroughDecisions(t *testing.T) {
	w := newSharedWorld(t)
	w.exec(`INSERT INTO events (event_id, statement, token_ids, lifecycle, known_at, last_news_at)
SELECT id, 'Fee switch', '{uniswap:UNI}', 'OPEN', '2026-12-01', '2026-12-01' FROM unnest(ARRAY['EVT-1', 'EVT-2']) id`)
	w.exec(`INSERT INTO agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
SELECT 'SES-' || n, 'EVT-' || n, 'OPEN', '2026-12-01', '2026-12-01', '{}', 'm', 'p' FROM generate_series(1, 2) n`)
	w.exec(`INSERT INTO decisions (decision_id, event_id, session_id, news_key, send, text, reason, model, prompt_version, build, created_at)
SELECT 'DEC-' || s || n, 'EVT-' || s, 'SES-' || s, 'item:' || n, n = 1, CASE n WHEN 1 THEN 'Fees are on' END, 'why', 'm', 'p', 'b',
  '2026-12-01 10:00:00.123456+00' FROM generate_series(1, 2) s, generate_series(1, 2) n`)
	var seen []string
	args := []string{"review", "list", "--limit", "1"}
	for range 5 {
		shown := w.told(0, args...)
		seen = append(seen, fmt.Sprint(inside(shown, "decisions", 0, "decision_id")))
		next := inside(shown, "pagination", "next_after")
		if next == nil {
			break
		}
		after, err := json.Marshal(next)
		must(t, err)
		args = []string{"review", "list", "--limit", "1", "--after", string(after)}
	}
	if !slices.Equal(seen, []string{"DEC-11", "DEC-12", "DEC-21", "DEC-22"}) {
		t.Errorf("pages: %v", seen)
	}
	sent := w.told(0, "review", "list", "--event-id", "EVT-2", "--sent")
	if all, _ := inside(sent, "decisions").([]any); len(all) != 1 || inside(all, 0, "text") != "Fees are on" {
		t.Errorf("the sent decisions of EVT-2: %v", sent)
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
