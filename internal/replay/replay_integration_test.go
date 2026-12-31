//go:build integration

package replay

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func (s *stage) given(changes record.Record) *Case {
	s.t.Helper()
	documents := record.Record{}
	for _, name := range append(configFiles(), "registry") {
		document, err := s.gen.YAML(name)
		must(s.t, err)
		documents[name] = document
	}
	registry := documents["registry"]
	delete(documents, "registry")
	first := news("i1", "2020-03-01T12:00:30Z")
	first["source_id"], first["title"], first["body"] = "S01", "Uniswap launches a fee switch", "The Uniswap fee switch is live."
	second := news("i2", "2020-03-01T12:15:00Z")
	second["source_id"], second["title"], second["body"] = "S30", "Uniswap fee switch analysed", "Media looks at the Uniswap launch."
	context := news("i3", "2020-03-01T11:00:00Z")
	value := with(record.Record{
		"registry": registry, "config": documents, "sheets": record.Record{uniswap: "# Uniswap\n\nFees go to the pools."},
		"items": []any{first, second, context},
		"market": []any{
			bar("2020-03-01T12:00:00Z", "2020-03-01T12:01:01Z"), bar("2020-03-01T12:05:00Z", "2020-03-01T20:00:00Z"),
			record.Record{"series": "TRADE", "known_at": "2020-03-01T12:00:00Z", "row": record.Record{}},
		},
		"supply": []any{unlocks("2020-03-01T12:02:00Z", "2020-03-01T12:00:00Z", record.Record{
			"schedule_as_of": "2020-02-01T00:00:00Z",
		})},
		"scores": []any{
			record.Record{"item": "i2", "question": "relevant", "value": 0.99},
			record.Record{"item": "i2", "question": "same_event", "candidate": "e1", "value": 0.99},
		},
		"messages": []any{
			record.Record{"at": "2020-03-01T12:01:00Z", "kind": "NEW_ITEM", "item": "i1"},
			record.Record{"at": "2020-03-01T12:10:00Z", "kind": "MILESTONE"},
			record.Record{"at": "2020-03-01T12:15:00Z", "kind": "ITEM_ADDED", "item": "i2"},
		},
		"web":      []any{page("2020-03-01T12:01:30Z", "Announcement", nil)},
		"receipts": []any{record.Record{"alert": 1, "message_id": 77, "at": "2020-03-01T12:03:00Z"}},
	})
	for key, change := range changes {
		value[key] = change
	}
	return ready(s.t, value)
}

func (s *stage) analyst(refusals *[]string) {
	s.think = func(_ context.Context, turn contracts.Turn, ask ask) error {
		note := func(answer record.Record) {
			if record.Str(answer, "status") != "OK" {
				*refusals = append(*refusals, record.Str(answer, "reason"))
			}
		}
		switch turn.Kind {
		case contracts.NewItem:
			note(ask("fetch_page", record.Record{"url": "https://x.io"}))
			note(ask("schedule_milestone", date()))
			note(ask("schedule_milestone", record.Record{"milestone": " ", "due_at": "2020-03-01T12:10:00Z"}))
			note(ask("decide", alert()))
		default:
			note(ask("decide", silence()))
		}
		return nil
	}
}

const timesSQL = `SELECT c.table_name || '.' || c.column_name FROM information_schema.columns c
JOIN information_schema.tables t USING (table_schema, table_name)
WHERE c.table_schema = 'tank' AND t.table_type = 'BASE TABLE' AND c.table_name <> 'schema_migrations'
  AND c.data_type = 'timestamp with time zone' ORDER BY 1`

func (s *stage) leaks(w *World) []string {
	s.t.Helper()
	var found []string
	for _, column := range strings.Split(s.list(w, timesSQL), " | ") {
		table, name, _ := strings.Cut(column, ".")
		if late := s.list(w, `SELECT count(*)::text FROM tank.`+table+` WHERE `+name+` >= '2021-01-01'`); late != "0" {
			found = append(found, column)
		}
	}
	for _, table := range []string{"klines_1m", "flow_bars_1m", "book_summaries", "readings", "liq_obs"} {
		late, err := w.ClickHouse.Rows(context.WithoutCancel(s.t.Context()),
			"SELECT count() AS n FROM mkt."+table+" WHERE recorded_at >= '2021-01-01'", nil)
		if err != nil {
			s.t.Error(err)
			continue
		}
		if n, _ := record.Int(late[0], "n"); n != 0 {
			found = append(found, table)
		}
	}
	return found
}

func TestAFreshSessionIn2020LeaksNoPresentTime(t *testing.T) {
	s := newStage(t)
	var refusals, leaks []string
	var filled, prices, timers, delivered, stored string
	s.analyst(&refusals)
	s.before = func(w *World) {
		leaks = s.leaks(w)
		filled = s.list(w, `SELECT concat_ws(' ', (SELECT count(*) FROM tank.events), (SELECT count(*) FROM tank.decisions),
(SELECT count(*) FROM tank.agent_messages), (SELECT count(*) FROM tank.token_sheets), (SELECT count(*) FROM tank.supply_obs))`)
		timers = s.list(w, `SELECT concat_ws(' ', status, fired_at AT TIME ZONE 'UTC') FROM tank.milestones`)
		delivered = s.list(w, `SELECT concat_ws(' ', status, message_id, sent_at AT TIME ZONE 'UTC') FROM tank.telegram_messages`)
		stored = s.list(w, `SELECT concat_ws(' ', external_id, status) FROM tank.items WHERE source_id <> 'WEB' ORDER BY external_id`)
		found, err := w.ClickHouse.Rows(context.WithoutCancel(t.Context()),
			"SELECT toString(recorded_at) AS at FROM mkt.klines_1m ORDER BY recorded_at", nil)
		if err != nil {
			t.Error(err)
		}
		for _, row := range found {
			prices += record.Str(row, "at") + ";"
		}
	}
	report := s.finished(s.given(nil), FreshSession)
	if len(leaks) != 0 {
		t.Fatalf("the present time is in %v", leaks)
	}
	same(t, s.kinds(), "NEW_ITEM MILESTONE ITEM_ADDED")
	if len(refusals) != 1 || refusals[0] != "milestone is empty" {
		t.Fatal(refusals)
	}
	same(t, prices, "2020-03-01 12:01:01.000000;2020-03-01 12:06:00.000000;")
	same(t, timers, "FIRED 2020-03-01 12:10:00")
	same(t, delivered, "SENT 77 2020-03-01 12:03:00")
	same(t, stored, "x-i1 DONE | x-i2 DONE | x-i3 BASELINE")
	if !strings.HasPrefix(filled, "1 3 ") || !strings.HasSuffix(filled, " 1 1") {
		t.Fatal(filled)
	}
	same(t, []any{report.Turns, report.EvidenceMode, len(s.closed)}, []any{3, ModeHistorical, 1})
	same(t, report.UnavailableEvidence, []any{record.Record{"kind": "MARKET_TRADES", "rows": 1}})
	same(t, []any{len(report.Output.Events), len(report.Output.Decisions), len(report.Output.Milestones), len(report.Output.ToolResults)}, []any{1, 3, 1, 6})
	s.absent(s.database)
}

func TestAUsedDatabaseIsRefused(t *testing.T) {
	s := newStage(t)
	database := func(url string) *store.Store {
		opened, err := store.Open(testkit.Context(t), store.Config{URL: url, MinConn: 1, MaxConn: 2, Clock: clock.System{}})
		must(t, err)
		t.Cleanup(opened.Close)
		return opened
	}
	c := s.given(nil)
	for table, statement := range map[string]string{
		"feeds": `INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S01', '0', '{}')`,
		"events": `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
VALUES ('EVT-1', 'x', 'OPEN', '2020-01-01', '2020-01-01')`,
	} {
		s.url = testkit.PostgresURL(t)
		_, err := database(s.url).Exec(testkit.Context(t), statement)
		must(t, err)
		_, err = s.run(c, FreshSession)
		refused(t, err, "replay requires an empty isolated repository: "+table+
			`; run the workflow step "Empty the replay database" first`)
	}
	s.url = testkit.EmptyPostgresURL(t)
	_, err := s.run(c, FreshSession)
	if err == nil || !strings.Contains(err.Error(), EmptyStep) {
		t.Fatal(err)
	}
	if s.world != nil {
		t.Fatal("services were built on a refused database")
	}
}

func TestASecondRunNeedsAnEmptyDatabase(t *testing.T) {
	s := newStage(t)
	s.finished(s.captured(), CapturedTools)
	_, err := s.run(s.captured(), CapturedTools)
	if err == nil || !strings.HasPrefix(err.Error(), "replay requires an empty isolated repository: ") {
		t.Fatal(err)
	}
}

func (s *stage) captured() *Case {
	event := "EVT-00000000000000000000000001"
	return s.given(record.Record{"story": record.Record{"event_id": event, "known_at": "2020-03-01T12:00:30Z"}, "calls": []any{
		record.Record{"n": 1, "at": "2020-03-01T12:01:20Z", "tool": "get_event", "arguments": record.Record{"event_id": event}},
		record.Record{
			"n": 2, "at": "2020-03-01T12:02:00Z", "tool": "fetch_page", "arguments": record.Record{"url": "https://x.io"},
			"status": "ERROR", "result": record.Record{"ok": false, "error": record.Record{
				"type": "HTTPStatusError", "reason": "Source request failed (HTTP 500)", "category": "SOURCE_HTTP",
			}},
		},
		record.Record{"n": 3, "at": "2020-03-01T12:02:10Z", "tool": "fetch_page", "arguments": record.Record{"url": "https://x.io"}},
		record.Record{"n": 4, "at": "2020-03-01T12:02:40Z", "tool": "get_market_truth", "arguments": record.Record{"token_ids": []any{uniswap}}},
		record.Record{"n": 5, "at": "2020-03-01T12:02:45Z", "tool": "schedule_milestone", "arguments": date()},
		record.Record{"n": 6, "at": "2020-03-01T12:02:50Z", "tool": "decide", "arguments": alert()},
		record.Record{"n": 7, "at": "2020-03-01T12:10:10Z", "tool": "decide", "arguments": silence()},
		record.Record{"n": 8, "at": "2020-03-01T12:16:00Z", "tool": "decide", "arguments": silence()},
	}})
}

func TestPort_replays_mutation_and_remaps_captured_generated_ids(t *testing.T) {
	s := newStage(t)
	c := s.captured()
	var leaks []string
	s.before = func(w *World) { leaks = s.leaks(w) }
	report := s.finished(c, CapturedTools)
	if len(leaks) != 0 {
		t.Fatalf("the present time is in %v", leaks)
	}
	if len(s.turns) != 0 {
		t.Fatal("captured tools ran an agent")
	}
	var statuses []any
	for _, row := range report.Output.ToolResults {
		statuses = append(statuses, record.Str(row, "tool")+" "+record.Str(row, "status"))
	}
	same(t, statuses, []any{
		"get_event OK", "fetch_page ERROR", "fetch_page OK", "get_market_truth OK", "schedule_milestone OK", "decide OK",
		"decide OK", "decide OK",
	})
	same(t, []any{
		len(report.Output.Events), len(report.Output.Decisions), len(report.Output.Milestones), len(report.Output.Analyses),
	}, []any{1, 3, 1, 1})
	about := 0
	for _, row := range report.Output.Decisions {
		if row["item_id"] != nil {
			about++
		}
	}
	same(t, about, 2)
	s.absent(s.database)
	for _, id := range s.closed {
		if _, err := os.Stat(s.sessions.Folder(id)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the folder of %s is left behind: %v", id, err)
		}
	}
	same(t, len(s.closed), 1)

	folder := t.TempDir()
	_, err := report.Save(folder, c)
	must(t, err)
	_, frozen, err := LoadBundle(folder, c.SHA256())
	must(t, err)
	s.url = testkit.PostgresURL(t)
	again := s.finished(c, CapturedTools)
	reproduced, err := Reproduced(frozen, again)
	must(t, err)
	if !reproduced {
		t.Fatal("captured tools do not reproduce their own output")
	}
}

func TestADateThatAPriceBroughtBackIsReplayedByItsName(t *testing.T) {
	event := "EVT-00000000000000000000000001"
	for name, want := range map[string]Status{"Holders sell": Completed, "Another name": Diverged} {
		s := newStage(t)
		c := s.given(record.Record{
			"story": record.Record{"event_id": event, "known_at": "2020-03-01T12:00:30Z"},
			"messages": []any{
				record.Record{"at": "2020-03-01T12:01:00Z", "kind": "NEW_ITEM", "item": "i1"},
				record.Record{"at": "2020-03-01T12:10:00Z", "kind": "MILESTONE", "milestone": name},
			},
			"calls": []any{
				record.Record{"n": 1, "at": "2020-03-01T12:02:00Z", "tool": "schedule_milestone", "arguments": date()},
				record.Record{"n": 2, "at": "2020-03-01T12:02:10Z", "tool": "schedule_milestone", "arguments": record.Record{
					"milestone": "Holders sell", "due_at": "2020-03-02T12:00:00Z", "token_id": uniswap, "move_percent": -5.0,
				}},
				record.Record{"n": 3, "at": "2020-03-01T12:02:50Z", "tool": "decide", "arguments": silence()},
				record.Record{"n": 4, "at": "2020-03-01T12:10:10Z", "tool": "decide", "arguments": silence()},
			},
		})
		report, err := s.run(c, CapturedTools)
		must(t, err)
		if report.Status != want {
			t.Fatalf("%s: %s %v %v", name, report.Status, report.Failure, report.Divergence)
		}
		if want == Diverged {
			same(t, record.Str(report.Divergence, "reason"), notFired)
			continue
		}
		fired := map[string]string{}
		for _, row := range report.Output.Milestones {
			fired[record.Str(row, "text")] = record.Str(row, "status")
		}
		if fired["Holders sell"] != "FIRED" || fired["First day of the fee"] != "ARMED" {
			t.Fatal(fired)
		}
	}
}

func (s *stage) ends(c *Case, status Status, reason string) *Report {
	s.t.Helper()
	report, err := s.run(c, FreshSession)
	must(s.t, err)
	got := report.Failure
	if status == Diverged {
		got = report.Divergence
	}
	if report.Status != status || record.Str(got, "reason") != reason {
		s.t.Fatalf("%s %v %v, want %s", report.Status, report.Failure, report.Divergence, reason)
	}
	s.absent(s.database)
	return report
}

func TestADateThatDoesNotComeDueDiverges(t *testing.T) {
	s := newStage(t)
	s.think = func(_ context.Context, turn contracts.Turn, ask ask) error {
		if turn.Kind == contracts.NewItem {
			ask("decide", alert())
		}
		return nil
	}
	report := s.ends(s.given(nil), Diverged, notFired)
	if report.Output == nil || len(report.Output.Events) != 1 {
		t.Fatal("a divergent run keeps what it produced")
	}
}

func TestAnAlertWithoutItsReceipt(t *testing.T) {
	for name, tc := range map[string]struct {
		receipts []any
		status   Status
		reason   string
	}{
		"no receipts":      {[]any{}, Failed, noReceipt},
		"of another alert": {[]any{record.Record{"alert": 2, "message_id": 1, "at": "2020-03-01T12:03:00Z"}}, Diverged, noLineage},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			var refusals []string
			s.analyst(&refusals)
			s.ends(s.given(record.Record{"receipts": tc.receipts}), tc.status, tc.reason)
		})
	}
}

func TestPort_missing_captures_explicit(t *testing.T) {
	s := newStage(t)
	s.think = func(_ context.Context, _ contracts.Turn, ask ask) error {
		ask("fetch_page", record.Record{"url": "https://unknown.io"})
		return nil
	}
	report := s.ends(s.given(nil), Failed, noToolCapture)
	if len(report.UnavailableEvidence) != 2 {
		t.Fatal(report.UnavailableEvidence)
	}
}

func TestTheAgentThatFailsOrNeverDecidesDoesNotComplete(t *testing.T) {
	s := newStage(t)
	s.think = func(context.Context, contracts.Turn, ask) error {
		return &contracts.TurnFailure{Reason: "x", Type: "X"}
	}
	s.ends(s.given(nil), Failed, turnFailed)

	s = newStage(t)
	c := s.given(record.Record{"messages": []any{record.Record{"at": "2020-03-01T12:01:00Z", "kind": "NEW_ITEM", "item": "i1"}}})
	s.ends(c, Failed, notFinished+c.itemID("i1"))
	same(t, s.kinds(), "NEW_ITEM NEW_ITEM")
}

func TestRoutingAgainstTheRecordedOneDiverges(t *testing.T) {
	s := newStage(t)
	var refusals []string
	s.analyst(&refusals)
	low := func(question string) []any {
		scores := []any{
			record.Record{"item": "i2", "question": "relevant", "value": 0.99},
			record.Record{"item": "i2", "question": "same_event", "candidate": "e1", "value": 0.99},
		}
		for _, score := range scores {
			if row := score.(record.Record); row["question"] == question {
				row["value"] = 0.0
			}
		}
		return scores
	}
	s.ends(s.given(record.Record{"scores": low("same_event")}), Diverged,
		"Fresh routing delivered the item as NEW_ITEM instead of ITEM_ADDED")
	s.url = testkit.PostgresURL(t)
	s.ends(s.given(record.Record{"scores": low("relevant")}), Diverged, notDelivered+"FILTERED_OUT")
	s.url = testkit.PostgresURL(t)
	s.ends(s.given(record.Record{"scores": []any{}}), Failed, "missing score")
}

func TestPort_missing_original_messages_refused_without_fallback(t *testing.T) {
	s := newStage(t)
	for reason, messages := range map[string][]any{
		"insufficient_fixture: missing original replay_messages":                       {},
		"fresh replay requires an initial item message without an original session id": {record.Record{"at": "2020-03-01T12:01:00Z", "kind": "MILESTONE"}},
		"insufficient_fixture: initial source item is absent":                          {record.Record{"at": "2020-03-01T12:00:00Z", "kind": "NEW_ITEM", "item": "i1"}},
	} {
		s.url = testkit.PostgresURL(t)
		report, err := s.run(s.given(record.Record{"messages": messages}), FreshSession)
		must(t, err)
		same(t, report.Failure, record.Record{"error_type": "ReplayError", "reason": reason})
	}
	s.url = testkit.PostgresURL(t)
	report, err := s.run(s.given(nil), CapturedTools)
	must(t, err)
	same(t, report.Failure["reason"], noCalls)
	if report.Output != nil || report.OutputSHA256 != "74234e98afe7498fb5daf1f36ac2d78acc339464f950703b8c019892f982b90b" {
		t.Fatal(report.OutputSHA256)
	}
}

func TestTheDeadlineAndTheCallerEndARun(t *testing.T) {
	s := newStage(t)
	s.think = func(ctx context.Context, _ contracts.Turn, _ ask) error {
		<-ctx.Done()
		return ctx.Err()
	}
	run := func(ctx context.Context, deadline time.Duration) *Report {
		s.url = testkit.PostgresURL(t)
		report, err := Run(ctx, s.given(nil), FreshSession, Deps{
			Gen: s.gen, DatabaseURL: s.url, ClickHouse: s.market, Build: s.build, Deadline: deadline,
		})
		must(t, err)
		s.absent(s.database)
		return report
	}
	same(t, run(testkit.Context(t), 2*time.Second).Failure["reason"], deadlineExpired)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	think := s.think
	s.think = func(inner context.Context, turn contracts.Turn, ask ask) error {
		cancel()
		return think(inner, turn, ask)
	}
	same(t, run(ctx, time.Minute).Failure["reason"], cancelled)
}

func TestAVerifiedFixtureKeepsItsAlertUnsent(t *testing.T) {
	s := newStage(t)
	var refusals []string
	s.analyst(&refusals)
	base := s.given(nil)
	raw, err := record.DecodeRecord(base.Raw())
	must(t, err)
	for _, value := range raw["items"].([]any) {
		value.(record.Record)["known_at"] = "2024-05-05T00:00:00Z"
	}
	raw["web"] = []any{page("2020-03-01T12:20:00Z", "Announcement", nil)}
	raw["receipts"] = []any{}
	raw["fixture"] = record.Record{"fixture_id": "F-07", "phases": []any{record.Record{"phase_id": "initial"}}, "known_at": record.Record{
		"i1": "2020-03-01T12:00:30Z", "i2": "2020-03-01T12:15:00Z", "i3": "2020-03-01T11:00:00Z",
	}}
	var leaks []string
	var delivered, observed string
	s.before = func(w *World) {
		leaks = s.leaks(w)
		delivered = s.list(w, `SELECT status FROM tank.telegram_messages`)
		observed = s.list(w, `SELECT (observed_at AT TIME ZONE 'UTC')::text FROM tank.items WHERE external_id = 'x-i1'`)
	}
	report := s.finished(ready(t, raw, verified7(t, raw)), FreshSession)
	if len(leaks) != 0 {
		t.Fatalf("the present time is in %v", leaks)
	}
	same(t, []any{delivered, observed, report.EvidenceMode}, []any{"PENDING", "2020-03-01 12:00:30", ModeFixture})
	same(t, refusals[0], noEvidence)
	same(t, record.Str(report.UnavailableEvidence[0].(record.Record), "at"), timeprec.ISO(at(t, "2020-03-01T12:01:00Z")))
	same(t, report.UnavailableEvidence[2], record.Record{"kind": "DELIVERY", "reason": notDelivery})
}

func TestAPanicEndsTheRunAndDropsItsDatabase(t *testing.T) {
	s := newStage(t)
	var database string
	report, err := Run(testkit.Context(t), s.given(nil), FreshSession, Deps{
		Gen: s.gen, DatabaseURL: s.url, ClickHouse: s.market, Deadline: 10 * time.Minute,
		Build: func(_ context.Context, w *World) (*Services, error) {
			database = w.ClickHouse.Database()
			panic("broken service")
		},
	})
	must(t, err)
	if report.Status == Completed || report.Output != nil || record.Str(report.Failure, "error_type") != "Panic" {
		t.Fatalf("%s %v", report.Status, report.Failure)
	}
	s.absent(database)
}
