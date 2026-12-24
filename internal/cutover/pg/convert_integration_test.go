//go:build integration

package pg

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestCheckWritesNothingAndConversionVerifies(t *testing.T) {
	c, _, admin := opened(t)
	oldTables := texts(t, admin, `SELECT format('%I.%I', table_schema, table_name) FROM information_schema.tables
WHERE table_type = 'BASE TABLE' AND table_schema IN ('ana', 'evt', 'ingest', 'mkt', 'ops', 'out', 'qa', 'reg', 'scout') ORDER BY 1`)
	before := contents(t, admin, oldTables...)
	report, err := c.Check(testkit.Context(t))
	if err != nil || len(report.Refused) > 0 {
		t.Fatalf("%v %+v", err, report.Refused)
	}
	for _, table := range newTables {
		if n := texts(t, admin, "SELECT count(*)::text FROM "+table)[0]; n != "0" {
			t.Errorf("the check left %s rows in %s", n, table)
		}
	}
	if done := convert(t, c); len(done.LeftOut) != len(report.LeftOut) {
		t.Errorf("the check announced %d notes, the conversion %d", len(report.LeftOut), len(done.LeftOut))
	}
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
	if after := contents(t, admin, oldTables...); after != before {
		t.Errorf("the old schemas changed: %s", firstDifference(before, after))
	}
}

func TestUnknownChatNamesAreRefusedWithAList(t *testing.T) {
	c, _, _ := opened(t)
	c.Chats.Names = nil
	report, err := c.Check(testkit.Context(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(report.Refused, Finding{"telegram_messages", "mock", "the chat has a name; pass its number with --chat mock=ID"}) {
		t.Errorf("%+v", report.Refused)
	}
	_, err = c.Convert(testkit.Context(t))
	var refusal *Refusal
	if !errors.As(err, &refusal) || len(refusal.Findings) != len(report.Refused) {
		t.Errorf("%v", err)
	}
}

func TestStoppedAtEveryStepAndRunAgain(t *testing.T) {
	c, _, admin := opened(t)
	var steps []string
	c.after = func(step string) error {
		if !slices.Contains(steps, step) {
			steps = append(steps, step)
		}
		return nil
	}
	convert(t, c)
	want := contents(t, admin, newTables...)
	if len(steps) < 2*len(newTables)-2 {
		t.Fatalf("only %d steps: %v", len(steps), steps)
	}
	killed := errors.New("killed")
	for _, at := range steps {
		empty(t, admin)
		c.after = func(step string) error {
			if step == at {
				return killed
			}
			return nil
		}
		if _, err := c.Convert(testkit.Context(t)); !errors.Is(err, killed) {
			t.Fatalf("%s: %v", at, err)
		}
		c.after = nil
		convert(t, c)
		if got := contents(t, admin, newTables...); got != want {
			t.Errorf("stopped at %s: %s", at, firstDifference(want, got))
		}
	}
	for table, n := range convert(t, c).Inserted {
		if n > 0 {
			t.Errorf("a finished conversion inserted %d rows in %s again", n, table)
		}
	}
	if got := contents(t, admin, newTables...); got != want {
		t.Errorf("a second run changed rows: %s", firstDifference(want, got))
	}
}

func TestEveryKindOfFaultIsFound(t *testing.T) {
	c, _, admin := converted(t)
	for _, one := range []struct{ check, name, sql string }{
		{CheckCounts, "a lost analysis", `DELETE FROM tank.token_analyses WHERE analysis_id = (SELECT min(analysis_id) FROM tank.token_analyses)`},
		{CheckReferences, "a fact with unknown evidence", `UPDATE tank.event_items SET facts = jsonb_set(facts, '{0,evidence,0,item_id}', '"ITM-NONE"') WHERE reading_id = 'OBS-SEED-open'`},
		{CheckReferences, "an input about an unknown item", `UPDATE tank.agent_messages SET content = jsonb_set(content::jsonb, '{payload,item_id}', '"ITM-NONE"') WHERE dedup_key = 'item:ITM-SEED-queued'`},
		{CheckFeeds, "a changed position", `UPDATE tank.feeds SET cursor = '{}' WHERE source_id = 'S24'`},
		{CheckItems, "a lost item", `DELETE FROM tank.items WHERE item_id = 'ITM-SEED-long'`},
		{CheckItems, "a foreign item", `INSERT INTO tank.items (item_id, source_id, external_id, feed, body, meta, observed_at, status) VALUES ('ITM-NEW', 'S30', 'n', 'f', 'b', '{}', now(), 'NEW')`},
		{CheckCalls, "a closed call", `UPDATE tank.calls SET closed_at = now(), closed_by = 'EXIT' WHERE call_id = 'CAL-SEED-open'`},
		{CheckWatches, "a lost watch", `DELETE FROM tank.watches WHERE watch_id = 'CND-SEED-armed'`},
		{CheckWatches, "a consumed trigger", `UPDATE tank.watches SET status = 'EXPIRED' WHERE watch_id = 'CND-SEED-fired'`},
		{CheckInputs, "a lost input", `DELETE FROM tank.agent_messages WHERE dedup_key = 'merge:EVT-SEED-absorbed'`},
		{CheckQuestions, "a question that is taken", `UPDATE tank.telegram_messages SET status = 'HANDLED' WHERE dedup_key = 'in:77:10'`},
		{CheckUnsent, "a lost card", `UPDATE tank.telegram_messages SET status = 'SUPERSEDED' WHERE dedup_key = 'card:EVT-SEED-open:3'`},
		{CheckSheets, "a changed sheet", `UPDATE tank.token_sheets SET markdown = markdown || ' ' WHERE sheet_id = 1`},
		{CheckSheets, "a proposal nobody is asked about", `DELETE FROM tank.telegram_messages WHERE kind = 'SHEET_PROPOSAL'`},
		{CheckLabels, "a lost label", `UPDATE tank.events SET reviews = '[]' WHERE event_id = 'EVT-SEED-closed'`},
		{CheckBaseline, "a feed as if never read", `UPDATE tank.feeds SET last_ok_at = NULL WHERE source_id = 'S03'`},
		{CheckWithAgent, "an item nobody continues", `DELETE FROM tank.agent_messages WHERE dedup_key = 'item:ITM-SEED-queued'`},
		{CheckIdentity, "another content", `UPDATE tank.items SET body = body || '!' WHERE item_id = 'ITM-SEED-open'`},
		{CheckIdentity, "another stored hash", `UPDATE tank.items SET content_hash = repeat('0', 64) WHERE item_id = 'ITM-SEED-open'`},
	} {
		t.Run(one.name, func(t *testing.T) {
			olddb.Exec(t, admin, one.sql)
			found := faults(t, c)
			if !slices.ContainsFunc(found, func(f Fault) bool { return f.Check == one.check }) {
				t.Errorf("%s not reported: %+v", one.check, found)
			}
			empty(t, admin)
			convert(t, c)
			if left := faults(t, c); len(left) > 0 {
				t.Fatalf("not clean again: %+v", left)
			}
		})
	}
}

func TestConvertedRows(t *testing.T) {
	_, _, admin := converted(t)
	for _, one := range []struct{ name, sql, want string }{
		{"items", `SELECT substr(item_id, 5) || ' ' || status || coalesce(' ' || outcome, '') FROM tank.items WHERE item_id LIKE 'ITM-SEED-%' OR item_id LIKE 'ITM-WAIT-%' ORDER BY item_id COLLATE "C"`,
			`SEED-added WITH_AGENT|SEED-bypassed NEW|SEED-filterexpired EXPIRED HTTPStatusError|SEED-filterfailed FAILED HTTPStatusError|SEED-first DONE|SEED-incomplete FAILED AGENT_INCOMPLETE|SEED-legacyreminded FAILED SESSION_FAILED|SEED-listing FILTERED_OUT BELOW_CUTOFF|SEED-long FILTERED_OUT BELOW_CUTOFF|SEED-media FILTERED_OUT BELOW_CUTOFF|SEED-moved DONE|SEED-noevent DONE NO_EVENT: Not a change|SEED-open DONE|SEED-queued WITH_AGENT|SEED-release FILTERED_OUT BELOW_CUTOFF|SEED-routefailed FAILED HTTPStatusError|SEED-sessionfailed FAILED SESSION_FAILED|SEED-skipped FILTERED_OUT BELOW_CUTOFF|SEED-unassessed DONE ASSESSMENT_INCOMPLETE|SEED-unfiltered NEW|SEED-unfinished NEW|SEED-unrouted NEW|WAIT-feed NEW|WAIT-feedtwo NEW|WAIT-listing NEW|WAIT-page NEW`},
		{"a finished item without a route stays finished", `SELECT status || ' ' || outcome FROM tank.items WHERE item_id = 'ITM-private'`, `DONE NO_EVENT: Материал повторяет ранее опубликованную новость`},
		{"bypassed items count as relevant", `SELECT relevance::text FROM tank.items WHERE item_id = 'ITM-SEED-bypassed'`, `1`},
		{"no unfinished item waits longer", `SELECT count(*)::text FROM tank.items WHERE status = 'NEW' AND (attempts <> 0 OR next_attempt_at > '2026-12-24T01:40:00Z')`, `0`},
		{"exchange assets and repositories", `SELECT coalesce(meta ->> 'repository', meta ->> 'assets') FROM tank.items WHERE item_id IN ('ITM-SEED-listing', 'ITM-SEED-release') ORDER BY 1`, `["okx|btc", "okx|symbol:old-usdt"]|owner/repo`},
		{"long external ids are hashed", `SELECT (external_id = encode(sha256(convert_to(repeat('x', 1500), 'UTF8')), 'hex'))::text FROM tank.items WHERE item_id = 'ITM-SEED-long'`, `true`},
		{"feeds", `SELECT source_id || ' ' || (last_ok_at IS NOT NULL) || ' ' || coalesce(last_error, '-') || ' ' || cardinality(recent_reads) FROM tank.feeds ORDER BY 1`,
			`S01 true - 50|S03 true - 50|S09 false ConnectError 0|S14 true - 50|S24 true - 50|S29 true HTTPStatusError 50|S30 true - 2`},
		{"cursors", `SELECT source_id || ' ' || cursor::text FROM tank.feeds WHERE source_id IN ('S03', 'S24', 'S29') ORDER BY 1`,
			`S03 {"boundary": "b-2"}|S24 {"boundary": "p-9", "pending_proposals": ["p-1", "p-2"]}|S29 {"accounts": {"sec_news": "1900"}}`},
		{"events", `SELECT substr(event_id, 10) || ' ' || lifecycle || coalesce(' ' || merged_into, '') FROM tank.events WHERE event_id LIKE 'EVT-SEED%' ORDER BY event_id COLLATE "C"`,
			`absorbed MERGED EVT-SEED-survivor|absorbedearlier MERGED EVT-SEED-absorbed|closed CLOSED|open OPEN|survivor OPEN`},
		{"facts", `SELECT reading_id || ' ' || event_id || ' ' || link || ' ' || jsonb_array_length(facts) || ' ' || jsonb_array_length(contradictions) FROM tank.event_items WHERE reading_id LIKE 'OBS-SEED%' ORDER BY 1`,
			`OBS-SEED-first EVT-SEED-survivor ORIGIN 1 0|OBS-SEED-moved EVT-SEED-survivor CORROBORATION 1 1|OBS-SEED-open EVT-SEED-open ORIGIN 2 0`},
		{"watches", `SELECT kind || ' ' || status || ' ' || text || ' ' || needs_clear || ' ' || (consumed_at IS NOT NULL) FROM tank.watches WHERE event_id LIKE 'EVT-SEED%' ORDER BY 1`,
			`METRIC ARMED Hourly close below the event invalidation level. false false|METRIC ARMED Hourly close below the event invalidation level. false false|METRIC ARMED Hourly close below the event invalidation level. true false|METRIC FIRED Hourly close below the event invalidation level. false false|MILESTONE CONFIRMED Launch false false|MILESTONE CONFIRMED Unlock false true|MILESTONE EXPIRED Listing false false|MILESTONE FIRED Vote ends false false|REVIEW FIRED Has it started? false false`},
		{"sessions", `SELECT CASE WHEN session_id LIKE 'SES-%' THEN 'started' ELSE session_id END || ' ' || status || coalesce(' ' || status_reason, '') FROM tank.agent_sessions WHERE session_id ~ '^(sesn_seed|SES-)' ORDER BY 1`,
			`sesn_seed_ended CLOSED RETENTION|sesn_seed_failed OPEN|sesn_seed_newer OPEN|sesn_seed_older FAILED A newer session of the event continues|sesn_seed_unnamed OPEN|started OPEN|started OPEN`},
		{"one open session an event", `SELECT count(*)::text FROM (SELECT event_id FROM tank.agent_sessions WHERE status = 'OPEN' AND event_id IS NOT NULL GROUP BY 1 HAVING count(*) > 1) d`, `0`},
		{"inputs", `SELECT content #>> '{payload,kind}' FROM tank.agent_messages ORDER BY id`,
			`ITEM_ADDED|NEW_ITEM|ITEM_ADDED|USER_QUESTION|USER_QUESTION|ITEM_ADDED|CONDITION_FIRED|CONDITION_FIRED|MILESTONE|MILESTONE|MILESTONE|CALL_EXPIRED`},
		{"a merge is one input", `SELECT (content -> 'payload' -> 'reading_ids')::text || ' ' || (content #>> '{payload,absorbed_event_id}') FROM tank.agent_messages WHERE dedup_key LIKE 'merge:%'`,
			`["OBS-SEED-moved"] EVT-SEED-absorbed`},
		{"cards", `SELECT dedup_key || ' ' || status || ' ' || coalesce(message_id::text, '-') || ' ' || coalesce(error, '-') FROM tank.telegram_messages WHERE dedup_key LIKE 'card:EVT-SEED%' ORDER BY 1`,
			`card:EVT-SEED-closed:1 FAILED - NOT_SENT_BEFORE_CUTOVER|card:EVT-SEED-open:1 SENT 501 -|card:EVT-SEED-open:2 SUPERSEDED - -|card:EVT-SEED-open:3 PENDING - ReadTimeout|card:EVT-SEED-survivor:1 FAILED - RuntimeError`},
		{"calls", `SELECT call_id || ' ' || coalesce(closed_by, 'OPEN') FROM tank.calls WHERE call_id LIKE 'CAL-SEED%' ORDER BY 1`, `CAL-SEED-expired EXPIRED|CAL-SEED-open OPEN`},
		{"incoming messages", `SELECT dedup_key || ' ' || status || coalesce(' ' || error, '') FROM tank.telegram_messages WHERE dedup_key LIKE 'in:77:%' ORDER BY 1`,
			`in:77:10 NEW|in:77:11 REFUSED KeyError|in:77:12 HANDLED|in:77:13 REFUSED|in:77:20 HANDLED|in:77:21 REFUSED ARCHIVED|in:77:22 HANDLED|in:77:23 HANDLED|in:77:24 HANDLED|in:77:25 HANDLED`},
		{"answers", `SELECT q.dedup_key || ' ' || (a.content ->> 'part') || ' ' || a.status || ' ' || (a.content ->> 'text') || coalesce(' ' || a.error, '') FROM tank.telegram_messages a JOIN tank.telegram_messages q ON q.id = (a.content ->> 'question')::bigint WHERE a.kind = 'ANSWER' AND q.chat_id = 77 ORDER BY 1`,
			`in:77:13 0 SENT Hint|in:77:21 0 PENDING Продолжить нельзя: сессия агента по этому сообщению закрыта после 7 дней без сообщений.|in:77:23 0 PENDING Bold answer|in:77:24 0 SENT One|in:77:24 1 FAILED Two UNCONFIRMED|in:77:24 2 PENDING Three|in:77:25 0 SENT Which question?`},
		{"notices", `SELECT regexp_replace(dedup_key, '^(entry-errors:S30).*|^(delivery-failed):.*', '\1\2') || ' ' || status FROM tank.telegram_messages WHERE kind = 'NOTICE' ORDER BY 1`,
			`delivery-failed PENDING|entry-errors:S30 PENDING|heartbeat:2026-12-23 FAILED|heartbeat:2026-12-24 SENT|stall:20261223T0115 SENT|stall:20261224T0115 PENDING`},
		{"the alarm that is over is marked", `SELECT dedup_key FROM tank.telegram_messages WHERE dedup_key LIKE 'stall:%' AND content ? 'recovered_at'`, `stall:20261223T0115`},
		{"ops cards", `SELECT dedup_key || ' ' || status || ' ' || coalesce(message_id::text, '-') || ' ' || sent_rev || '/' || wanted_rev FROM tank.telegram_messages WHERE dedup_key LIKE 'item:ITM-SEED%' ORDER BY 1`,
			`item:ITM-SEED-noevent SENT 802 1/1|item:ITM-SEED-open SENT 801 1/1|item:ITM-SEED-queued PENDING - 0/1|item:ITM-SEED-skipped SENT 804 1/1`},
		{"sheet proposals", `SELECT status || ' ' || reason || ' ' || base_revision || ' ' || (decided_at IS NOT NULL) FROM tank.token_sheets WHERE status <> 'APPROVED' ORDER BY 1`,
			`PROPOSED Fresh proposal. 1 false|STALE Outdated proposal. 1 true`},
		{"captured tokens", `SELECT token_id || ' ' || backfill_status || coalesce(' ' || backfill_reason, '') || ' ' || (expires_at IS NULL) FROM tank.capture_targets ORDER BY 1`,
			`bitcoin:BTC PENDING false|ethereum:ETH PARTIAL GAPS true`},
		{"supply", `SELECT kind || ' ' || date(ts) || coalesce(' ' || reason, '') FROM tank.supply_obs ORDER BY ts`, `EXCHANGE_INVENTORY 2026-12-14 INCOMPLETE|EXCHANGE_INVENTORY 2026-12-24`},
		{"labels", `SELECT event_id || ' ' || jsonb_array_length(reviews) FROM tank.events WHERE reviews <> '[]' UNION ALL SELECT event_id || ':' || version || ' ' || jsonb_array_length(reviews) FROM tank.cards WHERE reviews <> '[]' ORDER BY 1`,
			`EVT-SEED-closed 1|EVT-SEED-open:1 1`},
	} {
		if got := strings.Join(texts(t, admin, one.sql), "|"); got != one.want {
			t.Errorf("%s\n got %s\nwant %s", one.name, got, one.want)
		}
	}
}
