//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var at = time.Date(2020, 2, 29, 23, 59, 59, 123456000, time.UTC)

const addEvent = `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
VALUES ('EVT-1', 'x', 'OPEN', $1, $1)`

const (
	feedColumns     = "source_id, feed, cursor, reported_errors, last_poll_at, not_before, last_ok_at, last_error, recent_reads"
	eventColumns    = "event_id, statement, token_ids, entities, lifecycle, merged_into, known_at, last_news_at"
	analysisColumns = "analysis_id, event_id, token_id, cutoff, created_at, move_class, data_confidence, truth, build"
	sessionColumns  = "session_id, event_id, status, status_reason, opened_at, last_input_at, closed_at, turn_started_at, turn_attempts, next_turn_at, sheet_revisions, sandbox_spec, model, prompt_version"
	sheetColumns    = "sheet_id, token_id, revision, base_revision, status, markdown, reason, event_id, evidence_urls, created_at, decided_at, decided_by"
	targetColumns   = "event_id, token_id, active_from, expires_at, anchor, backfill_status, backfill_reason, backfill_finished_at"
	messageColumns  = "id, direction, kind, dedup_key, chat_id, message_id, reply_to, event_id, decision_id, item_id, session_id, sheet_id, content, status, wanted_rev, sent_rev, attempts, next_attempt_at, error, created_at, sent_at"
)

func TestAFeedIsInsertedAndReadBack(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	args := pgx.NamedArgs{
		"source": "S01", "feed": "https://example.com/?a=1&b=<2>", "cursor": json.RawMessage(`{"etag":"\"x\"","n":1.0}`),
		"errors": map[string]string{"h": "2020-02-29"}, "poll": at, "reads": []bool{true, false},
	}
	changed, err := store.Affected(ctx, s, `INSERT INTO tank.feeds (source_id, feed, cursor, reported_errors, last_poll_at, recent_reads)
VALUES (@source, @feed, @cursor, @errors, @poll::timestamptz, @reads)`, args)
	if err != nil || changed != 1 {
		t.Fatalf("%d %v", changed, err)
	}
	found, err := store.Collect[rows.Feed](ctx, s, "SELECT "+feedColumns+" FROM tank.feeds WHERE last_poll_at > @now::timestamptz - interval '1 day'", pgx.NamedArgs{"now": at})
	if err != nil || len(found) != 1 {
		t.Fatalf("%v %v", found, err)
	}
	feed := found[0]
	if feed.SourceID != "S01" || feed.Feed != args["feed"] || string(feed.Cursor) != `{"n": 1.0, "etag": "\"x\""}` ||
		feed.ReportedErrors["h"] != "2020-02-29" || !feed.LastPollAt.Equal(at) || feed.LastPollAt.Location() != time.UTC ||
		feed.LastError != nil || len(feed.RecentReads) != 2 || !feed.RecentReads[0] {
		t.Fatalf("%+v", feed)
	}
}

func TestOneSaysWhetherThereIsARow(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	if _, found, err := store.One[rows.Feed](ctx, s, "SELECT "+feedColumns+" FROM tank.feeds", nil); err != nil || found {
		t.Fatalf("%v %v", found, err)
	}
	if n, found, err := store.One[int64](ctx, s, "SELECT count(*) FROM tank.feeds", nil); err != nil || !found || n != 0 {
		t.Fatalf("%d %v %v", n, found, err)
	}
	if _, _, err := store.One[int32](ctx, s, "SELECT generate_series(1, 2)", nil); !errors.Is(err, pgx.ErrTooManyRows) {
		t.Fatal(err)
	}
	if moment, _, err := store.One[time.Time](ctx, s, "SELECT @at::timestamptz", pgx.NamedArgs{"at": at}); err != nil || moment != at {
		t.Fatalf("%s %v", moment, err)
	}
	empty, err := store.Collect[string](ctx, s, "SELECT source_id FROM tank.feeds", nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("%v %v", empty, err)
	}
	_, _, err = store.One[string](ctx, s, "SELECT nope FROM tank.feeds", nil)
	refused(t, err, "UndefinedColumn", "nope")
}

func TestDocumentsKeepTheirNumbersAndNulls(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	exec(t, s, addEvent, at)
	truth := record.Record{
		"whole": json.Number("14400"), "real": float64(14400), "huge": json.Number("9007199254740993"),
		"price": pydec.MustParse("1.50"), "at": at, "none": nil, "list": []any{"<&>", true},
	}
	exec(t, s, `INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
VALUES ('MTA-1', 'EVT-1', 'aave', $1, $1, $2, 'b')`, at, truth)
	stored := one[rows.Analysis](t, s, "SELECT "+analysisColumns+" FROM tank.token_analyses", nil)
	want := record.Record{
		"whole": json.Number("14400"), "real": float64(14400), "huge": json.Number("9007199254740993"),
		"price": "1.50", "at": "2020-02-29T23:59:59.123456Z", "none": nil, "list": []any{"<&>", true},
	}
	left, err := record.Canonical(stored.Truth)
	must(t, err)
	right, err := record.Canonical(want)
	must(t, err)
	if left != right {
		t.Fatalf("got  %s\nwant %s", left, right)
	}
	if stored.MoveClass != nil || stored.Cutoff != at {
		t.Fatalf("%+v", stored)
	}
	if _, _, err := store.One[rows.Event](ctx, s, "SELECT "+eventColumns+" FROM tank.events", nil); err != nil {
		t.Fatal(err)
	}
}

func TestDecimalsAreReadExactly(t *testing.T) {
	s := testkit.Postgres(t)
	type prices struct {
		Entry *pydec.Dec
		Stop  *pydec.Dec
		Plain pydec.Dec
	}
	entry := pydec.MustParse("0.100000000000000000000000000001")
	got := one[prices](t, s, "SELECT @entry::numeric AS entry, @stop::numeric AS stop, 1.50::numeric AS plain",
		pgx.NamedArgs{"entry": &entry, "stop": (*pydec.Dec)(nil)})
	if got.Entry.String() != entry.String() || got.Stop != nil || got.Plain.String() != "1.50" {
		t.Fatalf("%+v", got)
	}
}

const oneRowPerTable = `INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S', 'f', '{}');
INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, known_at, last_news_at)
  VALUES ('E', 'x', '{aave}', '[{"entity_id":"a","role":"SUBJECT"}]', 'OPEN', now(), now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
  VALUES ('SE', 'E', 'OPEN', now(), now(), '{"aave":3}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('SE', 'INPUT', 'item:I', '{"payload":{"a":"\u0000","n":1.0}}');
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, relevance, route, session_id, event_id)
  VALUES ('I', 'S', 'x', now(), 'WITH_AGENT', 0.35, '{"decision":"ADDED","scores":{"E":0.5}}', 'SE', 'E');
INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, created_at) VALUES ('M', 'E', 'vote', now(), 'ARMED', now());
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, milestone_id, send, text, reason, model, prompt_version, build, created_at)
  VALUES ('D', 'E', 'SE', 'item:I', 'I', 'M', true, 't', 'r', 'm', 'p', 'b', now());
INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('A', 'E', 'aave', now(), now(), '{"a":1}', 'b');
INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, created_at) VALUES ('aave', 0, 'PROPOSED', '#', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, status, created_at)
  VALUES ('OUT', 'ALERT', 'alert:D', -100, 'E', 'D', 'PENDING', now());
INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES ('E', 'aave', now(), now());
INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('aave', 'UNLOCKS', now(), '{}')`

func row[T any](t *testing.T, s *store.Store, columns, table string) T {
	t.Helper()
	return one[T](t, s, "SELECT "+columns+" FROM tank."+table, nil)
}

func TestEveryRowTypeMatchesItsTable(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, oneRowPerTable)
	row[rows.Feed](t, s, feedColumns, "feeds")
	row[rows.Sheet](t, s, sheetColumns, "token_sheets")
	row[rows.Target](t, s, targetColumns, "capture_targets")
	row[rows.SupplyObs](t, s, "*", "supply_obs")
	columns := one[string](t, s, `SELECT string_agg(column_name, ',') FROM information_schema.columns
WHERE table_schema = 'tank' AND table_name = 'items' AND column_name <> 'search'`, nil)
	item := row[rows.Item](t, s, columns, "items")
	if *item.Relevance != 0.35 || item.Route.Scores["E"] != 0.5 || item.Status != rows.ItemWithAgent || item.Outcome != nil || *item.EventID != "E" {
		t.Errorf("%+v", item)
	}
	if event := row[rows.Event](t, s, eventColumns, "events"); event.Entities[0].Role != "SUBJECT" || event.TokenIDs[0] != "aave" || event.MergedInto != nil {
		t.Errorf("%+v", event)
	}
	if decision := row[rows.Decision](t, s, "*", "decisions"); !decision.Send || *decision.Text != "t" || *decision.MilestoneID != "M" || decision.SourceURL != nil {
		t.Errorf("%+v", decision)
	}
	if milestone := row[rows.Milestone](t, s, "*", "milestones"); milestone.Status != rows.MilestoneArmed || milestone.FiredAt != nil {
		t.Errorf("%+v", milestone)
	}
	if alert := row[rows.TelegramMessage](t, s, messageColumns, "telegram_messages"); alert.Kind != rows.TelegramAlert || *alert.DecisionID != "D" {
		t.Errorf("%+v", alert)
	}
	if session := row[rows.Session](t, s, sessionColumns, "agent_sessions"); session.SheetRevisions["aave"] != 3 {
		t.Errorf("%+v", session)
	}
	if message := row[rows.Message](t, s, "*", "agent_messages"); string(message.Content) != `{"payload":{"a":"\u0000","n":1.0}}` || message.Seq != nil {
		t.Errorf("%s", message.Content)
	}
	if analysis := row[rows.Analysis](t, s, analysisColumns, "token_analyses"); analysis.Truth["a"] != json.Number("1") {
		t.Errorf("%+v", analysis)
	}
}

func TestCleanedTextIsAccepted(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	const add = "INSERT INTO tank.feeds (source_id, feed, cursor, last_error) VALUES ('S', $1, $2, $3)"
	raw, text := []byte(`{"a\u0000":"\ud800x\ud83d\ude00\\u0000"}`), "a\x00b\xed\xa0\x80\xff"
	if _, err := s.Exec(ctx, add, "raw", raw, "x"); err == nil {
		t.Fatal("PostgreSQL took U+0000")
	}
	exec(t, s, add, "clean", store.CleanJSON(raw), store.CleanText(text))
	feed := one[rows.Feed](t, s, "SELECT "+feedColumns+" FROM tank.feeds", nil)
	if string(feed.Cursor) != `{"a": "x😀\\u0000"}` || *feed.LastError != "ab\uFFFD" {
		t.Fatalf("%s %q", feed.Cursor, *feed.LastError)
	}
}

func TestANameWithoutAValueIsRefused(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	args := pgx.NamedArgs{"source": "S", "unused": 1, "nothing": nil}
	const where = "DELETE FROM pg_temp.none WHERE a = @source AND b = @nothing AND c = @sorce"
	_, err := store.Affected(ctx, s, where, args)
	refused(t, err, fault.ValueError, "Parameter 3 of the statement has no value")
	if _, _, err := store.One[string](ctx, s, "SELECT @sorce::text", args); err == nil {
		t.Fatal("a misspelled name was read as NULL")
	}
	if n := one[int32](t, s, "SELECT count(*)::int FROM (SELECT @source::text AS a, @nothing::text AS b) q WHERE a = @source AND b IS NULL", args); n != 1 {
		t.Fatal(n)
	}
}
