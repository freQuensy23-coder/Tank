//go:build integration

package timer

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

func (f *fixture) analysis(id, eventID, tokenID string, created time.Time) {
	f.Helper()
	watchtest.Exec(f, f.env.Store, `INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
VALUES ($1, $2, $3, $4, $5, '{}', 'b')`, id, eventID, tokenID, created.Add(-time.Hour), created)
}

func TestAnalysesAreRepeatedAtTheSameCutoff(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	for i, token := range []string{"BAD", "GOOD", "SEEN"} {
		f.analysis("an-"+token, "e", token, noon.Add(-10*time.Minute))
		finished := noon.Add(time.Duration(i-3) * time.Minute)
		if token == "SEEN" {
			finished = noon.Add(-11 * time.Minute)
		}
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at, backfill_status, backfill_finished_at) VALUES ('e', $1, $2, $2, 1, $3, 'COMPLETE', $4)`,
			token, noon.Add(-time.Hour), noon.Add(day), finished)
	}
	f.truth.Repeat = func(_ context.Context, _, tokenID string, _ time.Time) error {
		if tokenID == "BAD" {
			return fault.Value("secret text")
		}
		f.analysis("again", "e", tokenID, noon)
		return nil
	}
	if err := f.tick(noon); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
	f.ok(noon.Add(time.Minute))
	f.ok(noon.Add(2 * time.Minute))
	repeats := f.truth.Repeats()
	if len(repeats) != 2 || repeats[0].TokenID != "BAD" || repeats[1].TokenID != "GOOD" ||
		!repeats[1].Cutoff.Equal(noon.Add(-70*time.Minute)) || strings.Contains(f.log(), "secret") {
		t.Fatalf("%+v, log %s", repeats, f.log())
	}
	f.restart()
	if err := f.tick(noon.Add(3 * time.Minute)); fault.KindOf(err) != "ValueError" || len(f.truth.Repeats()) != 3 {
		t.Fatalf("%v, %+v", err, f.truth.Repeats())
	}
}

func TestAnAnalysisMadeMeanwhileIsNotRepeated(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	for i, token := range []string{"FIRST", "MADE", "OLD"} {
		f.analysis("an-"+token, "e", token, noon.Add(-40*time.Minute))
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at, backfill_status, backfill_finished_at) VALUES ('e', $1, $2, $2, 1, $3, 'COMPLETE', $4)`,
			token, noon.Add(-time.Hour), noon.Add(day), noon.Add(time.Duration(i-20)*time.Minute))
	}
	f.truth.Repeat = func(context.Context, string, string, time.Time) error {
		f.analysis("tool", "e", "MADE", noon)
		f.env.Clock.Advance(15 * time.Minute)
		return nil
	}
	f.ok(noon)
	if repeats := f.truth.Repeats(); len(repeats) != 1 || repeats[0].TokenID != "FIRST" {
		t.Fatalf("%+v", repeats)
	}
}

func TestTheSessionIsLockedBeforeTheWatchAndTheCall(t *testing.T) {
	for name, table := range map[string]string{"review": "watches", "milestone": "watches", "rule": "watches", "call": "calls"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			watchtest.AddEvent(t, f.env.Store, "e", noon)
			watchtest.Exec(t, f.env.Store, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at,
	sheet_revisions, model, prompt_version) VALUES ('s', 'e', 'OPEN', $1, $1, '{}', 'm', 'p')`, noon)
			switch name {
			case "review":
				watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "w", "e", noon))
			case "milestone":
				watchtest.AddWatches(t, f.env.Store, dated(rows.WatchMilestone, "w", "e", noon))
			case "rule":
				watchtest.AddWatches(t, f.env.Store, metric("w", "e", "T", noon.Add(day)))
				f.truth.Answer = func(context.Context, watchtest.Read) (record.Record, error) {
					return record.Record{"data_confidence": record.Record{"class": "HIGH"}}, nil
				}
			case "call":
				f.card("e", 1, noon.Add(-8*day), "SENT")
				f.call("c", "e", "T", noon.Add(-8*day))
			}
			ctx := testkit.Context(t)
			ticked := make(chan error, 1)
			watchtest.Must(t, f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				if _, err := agentdb.LockSessions(ctx, tx, "s"); err != nil {
					return err
				}
				go func() { ticked <- f.timer.Tick(testkit.Context(t), noon) }()
				f.waitForLock()
				_, err := tx.Exec(ctx, "SELECT 1 FROM tank."+table+" FOR NO KEY UPDATE NOWAIT")
				return err
			}))
			watchtest.Must(t, <-ticked)
			if keys := watchtest.Keys(t, f.env.Store); len(keys) != 1 {
				t.Fatalf("messages %q", keys)
			}
		})
	}
}

func TestARowSettledDuringItsMessageLeavesNoMessage(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.card("e", 1, noon.Add(-8*day), "SENT")
	f.call("c", "e", "T", noon.Add(-8*day))
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "r", "e", noon), dated(rows.WatchMilestone, "s", "e", noon))
	f.sessions.After = func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tank.watches SET status = 'CANCELLED'"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE tank.calls SET closed_at = now(), closed_by = 'EXIT'")
		return err
	}
	f.ok(noon)
	f.messages()
	f.watches("r ARMED, s ARMED")
	f.sessions.After = nil
	f.ok(noon.Add(time.Minute))
	f.messages("watch:r", "watch:s", "call-expired:c")
}

func TestDeletionKeepsWhatIsStillNeeded(t *testing.T) {
	f := newFixture(t)
	night := noon.Add(-10 * time.Hour)
	old, young := night.Add(-90*day-time.Second), night.Add(-90*day+time.Hour)
	for _, id := range []string{"e", "other"} {
		watchtest.AddEvent(t, f.env.Store, id, night)
	}
	f.analysis("shown", "e", "T", old)
	f.analysis("unused", "e", "T", old)
	f.analysis("young", "e", "T", young)
	f.card("other", 1, old, "SENT", "x", "shown")
	for id, closed := range map[string]*time.Time{"s-old": &old, "s-young": &young, "s-open": nil, "s-failed": &old} {
		status := map[string]string{"s-open": "OPEN", "s-failed": "FAILED"}[id]
		if status == "" {
			status = "CLOSED"
		}
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, closed_at,
	sheet_revisions, model, prompt_version) VALUES ($1, $2, $3, $3, $4, '{}', 'm', 'p')`, id, status, old, closed)
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.agent_messages (session_id, seq, kind, content, created_at)
SELECT $1, n, 'ASSISTANT', '{}', $2::timestamptz FROM generate_series(1, 1500) n`, id, old)
	}
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload) VALUES
	('T', 'UNLOCKS', '', $1, '{}'), ('U', 'UNLOCKS', '', $2, '{}'), ('T', 'EXCHANGE_INVENTORY', '', $1, '{}'),
	('U', 'EXCHANGE_INVENTORY', '', $3, '{}')`, night.Add(-8*day), night.Add(-6*day), old)
	for token, expired := range map[string]time.Time{"OLD": old, "YOUNG": young} {
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at) VALUES ('e', $1, $2, $2, 1, $2)`, token, expired)
	}
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.feeds (source_id, feed, cursor, reported_errors) VALUES
	('S', 'a', '{}', '{"old": "2026-07-19", "edge": "2026-07-20"}'), ('S', 'b', '{}', '{"old": "2026-07-19"}'), ('S', 'c', '{}', '{}')`)
	state := `SELECT concat_ws(' | ', (SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses),
	(SELECT string_agg(DISTINCT session_id, ',' ORDER BY session_id) FROM tank.agent_messages),
	(SELECT string_agg(token_id || ' ' || kind, ',' ORDER BY token_id, kind) FROM tank.supply_obs),
	(SELECT string_agg(token_id, ',' ORDER BY token_id) FROM tank.capture_targets),
	(SELECT string_agg(reported_errors::text, ',' ORDER BY feed) FROM tank.feeds))`
	before := watchtest.Text(t, f.env.Store, state)
	f.ok(night.Add(-time.Second))
	f.read(before, state)
	f.ok(night)
	after := `shown,young | s-failed,s-open,s-young | T EXCHANGE_INVENTORY,U UNLOCKS | YOUNG | {"edge": "2026-07-20"},{},{}`
	f.read(after, state)
	f.analysis("unused", "e", "T", old)
	f.ok(night.Add(time.Hour))
	f.read("shown,unused,young", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
	f.ok(night.Add(day))
	f.read("shown", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
	f.analysis("unused", "e", "T", old)
	f.ok(night)
	f.read("shown", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
}

func TestAFailedDeletionIsRepeatedNextMinuteAndDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.analysis("unused", "e", "T", noon.Add(-91*day))
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload)
VALUES ('T', 'UNLOCKS', '', $1, '{}')`, noon.Add(-8*day))
	admin := testkit.Admin(t, f.env.Store)
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.token_analyses RENAME TO hidden"); err != nil {
		t.Fatal(err)
	}
	if err := f.timer.steps[7].Run(testkit.Context(t), noon); err == nil {
		t.Fatal("the deletion must fail")
	}
	f.read("0", "SELECT count(*)::text FROM tank.supply_obs")
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.hidden RENAME TO token_analyses"); err != nil {
		t.Fatal(err)
	}
	f.ok(noon.Add(time.Minute))
	f.read("0", "SELECT count(*)::text FROM tank.token_analyses")
}
