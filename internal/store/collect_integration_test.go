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

const addEvent = `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ('EVT-1', 'x', 'OPEN', 'LIVE', false, 'LOW', $1, $1)`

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
	found, err := store.Collect[rows.Feed](ctx, s, "SELECT * FROM tank.feeds WHERE last_poll_at > @now::timestamptz - interval '1 day'", pgx.NamedArgs{"now": at})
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
	if _, found, err := store.One[rows.Feed](ctx, s, "SELECT * FROM tank.feeds", nil); err != nil || found {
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
	stored := one[rows.Analysis](t, s, "SELECT * FROM tank.token_analyses", nil)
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
	if stored.Decision != nil || stored.DecidedAt != nil || stored.Cutoff != at {
		t.Fatalf("%+v", stored)
	}
	if _, _, err := store.One[rows.Event](ctx, s, "SELECT * FROM tank.events", nil); err != nil {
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
INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, assessment, beneficiaries, reviews)
  VALUES ('E', 'x', '{aave}', '[{"entity_id":"a","role":"SUBJECT"}]', 'OPEN', 'LIVE', false, 'LOW', now(), now(), '{"dims":{"a":{"level":1.0}}}', '{"layers":{"DIRECT":{"status":"x"}}}', '[{"label":"USEFUL"}]');
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
  VALUES ('SE', 'E', 'OPEN', now(), now(), '{"aave":3}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('SE', 'INPUT', 'item:I', '{"payload":{"a":"\u0000","n":1.0}}');
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, relevance, route, session_id)
  VALUES ('I', 'S', 'x', now(), 'WITH_AGENT', 0.35, '{"decision":"ADDED","scores":{"E":0.5}}', 'SE');
INSERT INTO tank.event_items (reading_id, event_id, item_id, link, facts, contradictions)
  VALUES ('R', 'E', 'I', 'ORIGIN', '[{"fact_id":"R.1","evidence":[{"item_id":"I","quote":"q"}]}]', '[{"severity":"FATAL","fact_ids":["R.1"]}]');
INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, action, decision, decided_at, build)
  VALUES ('A', 'E', 'aave', now(), now(), '{"a":1}', 'START', '{"b":2.0}', now(), 'b');
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
  VALUES ('E', 1, 'FULL', 'MAJOR', '{aave}', '{"text":"t","rich_message":{"x":1}}', '{A}', '{"milestone_watch_ids":[]}', true, 'b', now());
INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, entry_price) VALUES ('C', 'E', 'aave', 1, now(), 101.50);
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at)
  VALUES ('W', 'E', 'aave', 'METRIC', 'DECISION', 't', '{"metric":"price"}', now(), 'ARMED', now());
INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, created_at) VALUES ('aave', 0, 'PROPOSED', '#', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at)
  VALUES ('OUT', 'CARD', 'card:E:1', -100, 'E', 1, 'PENDING', now());
INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES ('E', 'aave', 1, now(), now());
INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('aave', 'UNLOCKS', now(), '{}')`

func whole[T any](t *testing.T, s *store.Store, table string) T {
	t.Helper()
	return one[T](t, s, "SELECT * FROM tank."+table, nil)
}

func TestEveryRowTypeMatchesItsTable(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, oneRowPerTable)
	whole[rows.Feed](t, s, "feeds")
	whole[rows.Card](t, s, "cards")
	whole[rows.Sheet](t, s, "token_sheets")
	whole[rows.TelegramMessage](t, s, "telegram_messages")
	whole[rows.Target](t, s, "capture_targets")
	whole[rows.SupplyObs](t, s, "supply_obs")
	columns := one[string](t, s, `SELECT string_agg(column_name, ',') FROM information_schema.columns
WHERE table_schema = 'tank' AND table_name = 'items' AND column_name <> 'search'`, nil)
	item := one[rows.Item](t, s, "SELECT "+columns+" FROM tank.items", nil)
	if *item.Relevance != 0.35 || item.Route.Scores["E"] != 0.5 || item.Status != rows.ItemWithAgent || item.Outcome != nil {
		t.Errorf("%+v", item)
	}
	event := whole[rows.Event](t, s, "events")
	level := record.Path(event.Assessment.Dims, "a", "level")
	if event.Entities[0].Role != "SUBJECT" || record.PyStr(level) != "1.0" || event.Class != nil || event.Reviews[0].Label != "USEFUL" {
		t.Errorf("%+v, level %#v", event, level)
	}
	if reading := whole[rows.Reading](t, s, "event_items"); reading.Facts[0].Evidence[0].Quote != "q" || reading.Contradictions[0].FactIDs[0] != "R.1" {
		t.Errorf("%+v", reading)
	}
	if call := whole[rows.Call](t, s, "calls"); call.EntryPrice.String() != "101.50" || call.InvalidationPrice != nil {
		t.Errorf("%+v", call)
	}
	if watch := whole[rows.Watch](t, s, "watches"); watch.Expr["metric"] != "price" || watch.Role != nil {
		t.Errorf("%+v", watch)
	}
	if session := whole[rows.Session](t, s, "agent_sessions"); session.SheetRevisions["aave"] != 3 {
		t.Errorf("%+v", session)
	}
	if message := whole[rows.Message](t, s, "agent_messages"); string(message.Content) != `{"payload":{"a":"\u0000","n":1.0}}` || message.Seq != nil {
		t.Errorf("%s", message.Content)
	}
	if analysis := whole[rows.Analysis](t, s, "token_analyses"); analysis.Decision["b"] != 2.0 || *analysis.Action != "START" {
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
	feed := one[rows.Feed](t, s, "SELECT * FROM tank.feeds", nil)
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
