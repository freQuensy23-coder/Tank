//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheScriptBringsAnEmptyDatabaseToTheVersionOfTheBinary(t *testing.T) {
	ctx := testkit.Context(t)
	s, err := store.Open(ctx, store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	defer s.Close()
	if applied, err := s.Applied(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "The database has the migrations [], this binary needs [0001_baseline")
	script, err := store.MigrationScript(nil)
	must(t, err)
	exec(t, s, "BEGIN; SET LOCAL ROLE tank_owner;\n"+script+"COMMIT")
	must(t, s.CheckVersion(ctx))
	if applied, err := s.Applied(ctx); err != nil || !slices.Equal(applied, store.Versions()) {
		t.Fatalf("%v %v", applied, err)
	}
	if again, err := store.MigrationScript(store.Versions()); err != nil || again != "" {
		t.Fatalf("%q %v", again, err)
	}
	const contents = `SELECT string_agg(version || applied_at, ',') || (SELECT count(*) FROM pg_class WHERE relnamespace = 'tank'::regnamespace) FROM tank.schema_migrations`
	before := one[string](t, s, contents, nil)
	_, err = s.Exec(ctx, "BEGIN; SET LOCAL ROLE tank_owner;\n"+script+"COMMIT")
	refused(t, err, "DuplicateSchema", `schema "tank" already exists`)
	if after := one[string](t, s, contents, nil); after != before {
		t.Fatalf("before %s, after %s", before, after)
	}
	exec(t, s, "INSERT INTO tank.schema_migrations (version) VALUES ('9999_future')")
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "9999_future")
}

func TestADatabaseAtAnotherVersionIsRefused(t *testing.T) {
	ctx, s := testkit.Context(t), testkit.Postgres(t)
	must(t, s.CheckVersion(ctx))
	_, err := testkit.Admin(t, s).Exec(ctx, "UPDATE tank.schema_migrations SET version = '0000_older' WHERE version = '0001_baseline'")
	must(t, err)
	refused(t, s.CheckVersion(ctx), fault.RuntimeError, "The database has the migrations [0000_older 0002_deep_research 0003_one_decision 0004_wake_on_price], this binary needs [0001_baseline 0002_deep_research 0003_one_decision 0004_wake_on_price]")
}

func TestTheServiceRoleCannotApplyTheBaseline(t *testing.T) {
	s, err := store.Open(testkit.Context(t), store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	defer s.Close()
	script, err := store.MigrationScript(nil)
	must(t, err)
	_, err = s.Exec(testkit.Context(t), "BEGIN; SET LOCAL ROLE tank;\n"+script+"COMMIT")
	refused(t, err, "RaiseException", "run the baseline as the owner role")
	if applied, err := s.Applied(testkit.Context(t)); err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
}

type check struct{ rule, query, want string }

const (
	runningTurns  = `SELECT string_agg(session_id, ' ' ORDER BY session_id) FROM tank.agent_sessions WHERE turn_started_at IS NOT NULL OR turn_attempts > 0 OR next_turn_at IS NOT NULL`
	waitingInputs = `SELECT string_agg(dedup_key, ' ' ORDER BY dedup_key) FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NULL`
	newItems      = `SELECT string_agg(concat_ws(' ', item_id, relevance, session_id, event_id, outcome), ', ' ORDER BY item_id) FROM tank.items WHERE status = 'NEW'`
	watches       = `SELECT string_agg(watch_id || ' ' || status, ', ' ORDER BY watch_id) FROM tank.watches`
	milestones    = `SELECT string_agg(milestone_id || ' ' || status, ', ' ORDER BY milestone_id) FROM tank.milestones`
	messages      = `SELECT string_agg(concat_ws(' ', kind, dedup_key, decision_id, status, message_id), ', ' ORDER BY id) FROM tank.telegram_messages`
	allRows       = `SELECT string_agg(line, E'\n' ORDER BY line COLLATE "C") FROM (
SELECT 'event' || to_jsonb(t)::text AS line FROM tank.events t UNION ALL SELECT 'session' || to_jsonb(t)::text FROM tank.agent_sessions t
UNION ALL SELECT 'input' || to_jsonb(t)::text FROM tank.agent_messages t UNION ALL SELECT 'item' || to_jsonb(t)::text FROM tank.items t
UNION ALL SELECT 'watch' || to_jsonb(t)::text FROM tank.watches t UNION ALL SELECT 'card' || to_jsonb(t)::text FROM tank.cards t
UNION ALL SELECT 'milestone' || to_jsonb(t)::text FROM tank.milestones t UNION ALL SELECT 'decision' || to_jsonb(t)::text FROM tank.decisions t
UNION ALL SELECT 'message' || to_jsonb(t)::text FROM tank.telegram_messages t UNION ALL SELECT 'order' || to_jsonb(t)::text FROM tank.capture_targets t) r`
)

func takenOver(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(testkit.Context(t), store.Config{URL: testkit.EmptyPostgresURL(t)})
	must(t, err)
	t.Cleanup(s.Close)
	script, err := store.MigrationScript(nil)
	must(t, err)
	const mark = "INSERT INTO tank.schema_migrations (version) VALUES ('0002_deep_research');\n"
	before, after, found := strings.Cut(script, mark)
	if !found {
		t.Fatal("the script does not record its second migration")
	}
	const wrap = "BEGIN; SET LOCAL ROLE tank_owner;\n"
	exec(t, s, wrap+before+mark+"COMMIT")
	exec(t, s, string(testkit.Fixture(t, "schema/previous_release.sql")))
	exec(t, s, wrap+after+"COMMIT")
	convert(t, s, "take_over")
	return s
}

func convert(t *testing.T, s *store.Store, function string) {
	t.Helper()
	exec(t, s, "BEGIN; SET LOCAL ROLE tank_owner; SELECT tank."+function+"(); COMMIT")
}

func changesNothing(t *testing.T, s *store.Store, function string) {
	t.Helper()
	before := one[string](t, s, allRows, nil)
	convert(t, s, function)
	if after := one[string](t, s, allRows, nil); after != before {
		t.Fatalf("%s changed rows\nbefore\n%s\nafter\n%s", function, before, after)
	}
}

func checkAll(t *testing.T, s *store.Store, checks []check) {
	t.Helper()
	for _, c := range checks {
		if got := one[string](t, s, c.query, nil); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.rule, got, c.want)
		}
	}
}

func TestThePreviousRowsAreTakenOver(t *testing.T) {
	s := takenOver(t)
	checkAll(t, s, []check{
		{"T1 a closed story for a session without one", `SELECT string_agg(concat_ws(' ', s.session_id, s.status, e.event_id, e.lifecycle, e.statement), ', ' ORDER BY s.session_id)
FROM tank.agent_sessions s JOIN tank.events e ON e.event_id = s.event_id WHERE s.session_id IN ('SES-5', 'SES-6', 'SES-7')`,
			"SES-5 OPEN EVT-5 CLOSED running, SES-6 OPEN EVT-6 CLOSED junk, SES-7 OPEN EVT-7 CLOSED Unknown story"},
		{"T2 articles for the agent again", newItems, "ITM-2 0.9, ITM-5 0.9, ITM-7 0.9, ITM-8"},
		{"T3 only the question still runs", runningTurns, "SES-4"},
		{"T4 dates", milestones, "CND-1 ARMED, CND-2 ARMED, CND-5 FIRED, CND-6 ARMED"},
		{"T4 no watch is armed", watches, "CND-1 CANCELLED, CND-2 CANCELLED, CND-3 CANCELLED, CND-4 CANCELLED, CND-5 CONFIRMED, CND-6 CANCELLED"},
		{"T5 only the question still waits", waitingInputs, "telegram:77"},
		{"T6 the story of an article", `SELECT string_agg(item_id || ' ' || event_id, ', ' ORDER BY item_id) FROM tank.items`,
			"ITM-1 EVT-1, ITM-3 EVT-3, ITM-6 EVT-6, ITM-9 EVT-1, WEB-1 EVT-1, WEB-2 EVT-2"},
		{"T7 delivered cards are decisions", `SELECT string_agg(concat_ws(' ', decision_id, session_id, news_key, item_id, text, source_url), ', ' ORDER BY decision_id) FROM tank.decisions WHERE send`,
			"DEC-EVT-1-1 SES-1 alert:EVT-1:1 ITM-1 card one https://x, DEC-EVT-3-1 SES-3 alert:EVT-3:1 ITM-3 card three"},
		{"T7 their messages are alerts, the unsent one is gone", messages, "ALERT card:EVT-1:1 DEC-EVT-1-1 SENT 10, ALERT card:EVT-3:1 DEC-EVT-3-1 SENT 11"},
		{"T7 a closed session where there was none", `SELECT status || ' ' || status_reason || ' ' || event_id FROM tank.agent_sessions WHERE session_id = 'SES-3'`, "CLOSED RETENTION EVT-3"},
		{"T8 other finished articles", `SELECT string_agg(concat_ws(' ', decision_id, event_id, session_id, news_key, item_id, reason), ', ' ORDER BY decision_id) FROM tank.decisions WHERE NOT send`,
			"DEC-ITM-6 EVT-6 SES-6 item:ITM-6 ITM-6 old news, DEC-ITM-9 EVT-1 SES-1 item:ITM-9 ITM-9 No reason was recorded."},
		{"T8 dated when the article reached the agent", `SELECT date_trunc('hour', now() - created_at)::text FROM tank.decisions WHERE item_id = 'ITM-6'`, "03:00:00"},
		{"T9 no invalidated story", `SELECT string_agg(event_id, ' ' ORDER BY event_id) FROM tank.events WHERE lifecycle = 'CLOSED'`, "EVT-3 EVT-5 EVT-6 EVT-7"},
		{"T9 an order ends", `SELECT string_agg((expires_at - anchor)::text, ' ') FROM tank.capture_targets`, "3 days"},
	})
	changesNothing(t, s, "take_over")
}

func TestRowsOfThisReleaseAreHandedBackAndTakenOverAgain(t *testing.T) {
	s := takenOver(t)
	exec(t, s, string(testkit.Fixture(t, "schema/this_release.sql")))
	changesNothing(t, s, "take_over")
	const decided = "UPDATE tank.agent_sessions SET turn_started_at = now() WHERE session_id = 'SES-N3'"
	exec(t, s, decided)
	convert(t, s, "take_over")
	checkAll(t, s, []check{{"a turn that was stopped after its decision ends", runningTurns, "SES-1 SES-4 SES-N2 SES-N4"}})
	exec(t, s, decided)

	convert(t, s, "hand_back")
	checkAll(t, s, []check{
		{"H1 unfinished articles", newItems, "ITM-2 0.9, ITM-5 0.9, ITM-7 0.9, ITM-8, ITM-N2, ITM-N4"},
		{"H2 only questions still run", runningTurns, "SES-4 SES-N4"},
		{"H3 only questions still wait", waitingInputs, "telegram:77 telegram:78"},
		{"H4 dates are off", milestones, "CND-1 CANCELLED, CND-2 CANCELLED, CND-5 FIRED, CND-6 CANCELLED, MST-1 CANCELLED, MST-2 FIRED"},
		{"H4 their watches are armed", watches, "CND-1 ARMED, CND-2 ARMED, CND-3 CANCELLED, CND-4 CANCELLED, CND-5 CONFIRMED, CND-6 ARMED, MST-1 ARMED"},
		{"H5 alerts are cards", messages,
			"CARD card:EVT-1:1 DEC-EVT-1-1 SENT 10, CARD card:EVT-3:1 DEC-EVT-3-1 SENT 11, CARD card:EVT-N1:1 DEC-A PENDING, CARD card:EVT-1:2 DEC-C SENT 21"},
		{"H5 with frozen texts", `SELECT string_agg(concat_ws(' ', event_id, version, session_id, body->>'text', body->'source'->>'url'), ', ' ORDER BY event_id, version)
FROM tank.cards WHERE kind = 'FULL' AND class = 'MATERIAL'`, "EVT-1 2 SES-1 later alert https://q, EVT-N1 1 SES-N1 alert text https://p"},
		{"H6 stories have a class", `SELECT string_agg(event_id, ' ' ORDER BY event_id) FROM tank.events WHERE class = 'LOW'`, "EVT-2 EVT-3 EVT-4 EVT-5 EVT-6 EVT-7 EVT-N1 EVT-N2 EVT-N3 EVT-N4"},
		{"H6 articles without a message", `SELECT string_agg(item_id || ' ' || outcome, ', ' ORDER BY item_id) FROM tank.items`, "ITM-6 NO_EVENT: old news, ITM-N3 NO_EVENT: not new"},
	})
	changesNothing(t, s, "hand_back")

	convert(t, s, "take_over")
	checkAll(t, s, []check{
		{"the same dates are armed", milestones, "CND-1 ARMED, CND-2 ARMED, CND-5 FIRED, CND-6 ARMED, MST-1 ARMED, MST-2 FIRED"},
		{"no watch is armed", `SELECT count(*)::text FROM tank.watches WHERE status = 'ARMED'`, "0"},
		{"the same alerts have the same decisions", messages,
			"ALERT card:EVT-1:1 DEC-EVT-1-1 SENT 10, ALERT card:EVT-3:1 DEC-EVT-3-1 SENT 11, ALERT card:EVT-N1:1 DEC-A PENDING, ALERT card:EVT-1:2 DEC-C SENT 21"},
		{"no decision is new", `SELECT string_agg(decision_id, ' ' ORDER BY decision_id COLLATE "C") FROM tank.decisions`, "DEC-A DEC-B DEC-C DEC-EVT-1-1 DEC-EVT-3-1 DEC-ITM-6 DEC-ITM-9"},
	})
	changesNothing(t, s, "take_over")
}

func TestTheServiceNeedsNoColumnOfThePreviousRelease(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ('EVT-1', 'x', 'OPEN', now(), now())`)
	exec(t, s, `INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor) VALUES ('EVT-1', 't', now(), now(), now())`)
	for _, function := range []string{"take_over", "hand_back"} {
		_, err := s.Exec(testkit.Context(t), "SELECT tank."+function+"()")
		refused(t, err, "InsufficientPrivilege", function)
	}
}
