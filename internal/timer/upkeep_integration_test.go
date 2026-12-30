//go:build integration

package timer

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (f *fixture) analysis(id, eventID, tokenID string, created time.Time) {
	f.Helper()
	f.exec(`INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
VALUES ($1, $2, $3, $4, $5, '{}', 'b')`, id, eventID, tokenID, created.Add(-time.Hour), created)
}

func TestDeletionKeepsWhatIsStillNeeded(t *testing.T) {
	f := newFixture(t)
	night := noon.Add(-10 * time.Hour)
	old, young := night.Add(-90*day-time.Second), night.Add(-90*day+time.Hour)
	f.event("e", night)
	f.analysis("unused", "e", "T", old)
	f.analysis("young", "e", "T", young)
	for id, closed := range map[string]*time.Time{"s-old": &old, "s-young": &young, "s-open": nil, "s-failed": &old} {
		status := map[string]string{"s-open": "OPEN", "s-failed": "FAILED"}[id]
		if status == "" {
			status = "CLOSED"
		}
		f.event(id, night)
		f.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at,
	sheet_revisions, model, prompt_version) VALUES ($1, $1, $2, $3, $3, $4, '{}', 'm', 'p')`, id, status, old, closed)
		f.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, content, created_at)
SELECT $1, n, 'ASSISTANT', '{}', $2::timestamptz FROM generate_series(1, 1500) n`, id, old)
	}
	f.exec(`INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload) VALUES
	('T', 'UNLOCKS', '', $1, '{}'), ('U', 'UNLOCKS', '', $2, '{}'), ('T', 'EXCHANGE_INVENTORY', '', $1, '{}'),
	('U', 'EXCHANGE_INVENTORY', '', $3, '{}')`, night.Add(-8*day), night.Add(-6*day), old)
	for token, expired := range map[string]time.Time{"OLD": old, "YOUNG": young} {
		f.exec(`INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, expires_at)
VALUES ('e', $1, $2, $2, $2)`, token, expired)
	}
	f.exec(`INSERT INTO tank.feeds (source_id, feed, cursor, reported_errors) VALUES
	('S', 'a', '{}', '{"old": "2026-07-19", "edge": "2026-07-20"}'), ('S', 'b', '{}', '{"old": "2026-07-19"}'), ('S', 'c', '{}', '{}')`)
	state := `SELECT concat_ws(' | ', (SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses),
	(SELECT string_agg(DISTINCT session_id, ',' ORDER BY session_id) FROM tank.agent_messages),
	(SELECT string_agg(token_id || ' ' || kind, ',' ORDER BY token_id, kind) FROM tank.supply_obs),
	(SELECT string_agg(token_id, ',' ORDER BY token_id) FROM tank.capture_targets),
	(SELECT string_agg(reported_errors::text, ',' ORDER BY feed) FROM tank.feeds))`
	before := f.text(state)
	f.ok(night.Add(-time.Second))
	f.read(before, state)
	f.ok(night)
	after := `young | s-failed,s-open,s-young | T EXCHANGE_INVENTORY,U UNLOCKS | YOUNG | {"edge": "2026-07-20"},{},{}`
	f.read(after, state)
	f.analysis("unused", "e", "T", old)
	f.ok(night.Add(time.Hour))
	f.read("unused,young", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
	f.ok(night.Add(day))
	f.read("0", "SELECT count(*)::text FROM tank.token_analyses")
	f.analysis("unused", "e", "T", old)
	f.ok(night)
	f.read("0", "SELECT count(*)::text FROM tank.token_analyses")
}

func TestAFailedDeletionIsRepeatedNextMinuteAndDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon)
	f.analysis("unused", "e", "T", noon.Add(-91*day))
	f.exec(`INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload)
VALUES ('T', 'UNLOCKS', '', $1, '{}')`, noon.Add(-8*day))
	admin := testkit.Admin(t, f.env.Store)
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.token_analyses RENAME TO hidden"); err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(f.timer.steps, func(s *step) bool { return s.Name == "retention" })
	if err := f.timer.steps[at].Run(testkit.Context(t), noon); err == nil {
		t.Fatal("the deletion must fail")
	}
	f.read("0", "SELECT count(*)::text FROM tank.supply_obs")
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.hidden RENAME TO token_analyses"); err != nil {
		t.Fatal(err)
	}
	f.ok(noon.Add(time.Minute))
	f.read("0", "SELECT count(*)::text FROM tank.token_analyses")
}

func TestTwoTimersDeleteManyRows(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon)
	f.exec(`INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
SELECT 'an-' || n, 'e', 'T', $1, $1, '{}', 'b' FROM generate_series(1, 3500) n`, noon.Add(-91*day))
	f.analysis("young", "e", "T", noon.Add(-89*day))
	ctx, results := testkit.Context(t), make(chan error, 2)
	first := f.timer
	f.restart()
	for _, timer := range []*Timer{first, f.timer} {
		go func() { results <- timer.Tick(ctx, noon) }()
	}
	must(t, errors.Join(<-results, <-results))
	f.read("1", `SELECT count(*)::text FROM tank.token_analyses`)
}
