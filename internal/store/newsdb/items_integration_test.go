//go:build integration

package newsdb_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func ids(items []rows.Item) string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.ItemID
	}
	return strings.Join(names, " ")
}

func TestAnItemIsReadBackAsItWasInserted(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	insert(t, s, news("first"))
	item := rows.Item{
		ItemID: "full", SourceID: "S24", ExternalID: "0xab|active", Feed: ptr("https://hub/graphql"), URL: ptr("https://e.org"),
		Title: ptr("Т"), Body: ptr(""), ContentHash: ptr("h"),
		Meta: record.Record{
			"scores": []any{1.5, json.Number("2")}, "scores_total": 3.0, "state": nil, "agencies": []any{record.Record{"id": json.Number("497")}},
		},
		PublishedAt: ptr(later(-time.Hour)), PublishedPrecision: ptr(rows.PrecisionDay), ObservedAt: later(123456 * time.Microsecond),
		Status: rows.ItemDuplicate, Outcome: ptr("why"), DuplicateOf: ptr("first"), Priority: 2, Attempts: 4,
		NextAttemptAt: later(time.Hour), Relevance: ptr(0.35),
		Route: &rows.Route{
			Decision: "ADDED", Basis: "b", EventID: "EVT-1", Candidates: []string{"EVT-1"}, Scores: map[string]float64{"EVT-1": 0.83}, Reanalysis: 1,
		},
		ScoringCalls: 2, ScoringTokensIn: 900, ScoringTokensOut: 7, ScoredAt: ptr(now), SessionID: ptr("SES-1"), EventID: ptr("EVT-SES-1"),
	}
	insert(t, s, item)
	same(t, get(t, s, "full"), item)
	missing, err := newsdb.Get(testkit.Context(t), s, "nope")
	if missing != nil || err != nil {
		t.Fatalf("%v %v", missing, err)
	}
}

func TestInsertFillsDefaultsAndRemovesWhatPostgresRefuses(t *testing.T) {
	s := testkit.Postgres(t)
	insert(t, s, rows.Item{
		ItemID: "i", SourceID: "S01", ExternalID: "a\x00b", Status: rows.ItemNew, ObservedAt: now,
		Title: ptr("x\x00y"), Body: ptr("lone \xed\xa0\x80 surrogate"), URL: ptr("u\x00"), Feed: ptr("f\x00"),
		Meta: record.Record{"k\x00": []any{"v\x00", "lone \xed\xa0\x80 surrogate"}, "tail\\u0000": "kept"},
	})
	same(t, get(t, s, "i"), rows.Item{
		ItemID: "i", SourceID: "S01", ExternalID: "ab", Status: rows.ItemNew, ObservedAt: now, NextAttemptAt: now,
		Title: ptr("xy"), Body: ptr("lone  surrogate"), URL: ptr("u"), Feed: ptr("f"), Priority: 1,
		Meta: record.Record{"k": []any{"v", "lone  surrogate"}, "tail\\u0000": "kept"},
	})
}

func TestAPublicationIsStoredOnce(t *testing.T) {
	s := testkit.Postgres(t)
	insert(t, s, news("a"))
	change(t, s, false, func(ctx context.Context, tx store.Tx) (bool, error) {
		again := news("b")
		again.ExternalID, again.Body = "ext-a", ptr("changed")
		return newsdb.Insert(ctx, tx, again)
	})
	other := news("c")
	other.SourceID, other.ExternalID = "S02", "ext-a"
	insert(t, s, other)
	known, err := newsdb.Known(testkit.Context(t), s, "S01", []string{"ext-a", "ext-\x00a", "ext-zz"})
	must(t, err)
	same(t, known, map[string]string{"ext-a": "a"})
	known, err = newsdb.Known(testkit.Context(t), s, "S01", nil)
	must(t, err)
	same(t, known, map[string]string{})
	if get(t, s, "a"); *get(t, s, "a").Body != "Body" {
		t.Fatal("the stored text was replaced")
	}
}

func TestPollsThatDeriveTheSameIDInsertItOnce(t *testing.T) {
	s := testkit.Postgres(t)
	for round := range 200 {
		var group sync.WaitGroup
		var inserted atomic.Int32
		start := make(chan struct{})
		for range 12 {
			group.Go(func() {
				<-start
				err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
					ok, err := newsdb.Insert(ctx, tx, news(fmt.Sprint(round)))
					if ok {
						inserted.Add(1)
					}
					return err
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		group.Wait()
		if inserted.Load() != 1 {
			t.Fatalf("round %d: %d inserts", round, inserted.Load())
		}
	}
}

func TestTwoPollsInsertOnePublicationOnce(t *testing.T) {
	s := testkit.Postgres(t)
	var group sync.WaitGroup
	var inserted atomic.Int32
	for i := range 8 {
		group.Go(func() {
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				item := news("i" + string(rune('0'+i)))
				item.ExternalID = "same"
				ok, err := newsdb.Insert(ctx, tx, item)
				if ok {
					inserted.Add(1)
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if inserted.Load() != 1 {
		t.Fatalf("%d inserts", inserted.Load())
	}
}

func TestTheArticlesOfAStoryAreReadInTheirOrder(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	session(t, s, "SES-2")
	for _, c := range []struct {
		id, event string
		status    rows.ItemStatus
		observed  time.Duration
	}{
		{"late", "EVT-SES-1", rows.ItemWithAgent, time.Minute}, {"b", "EVT-SES-1", rows.ItemDone, 0}, {"A", "EVT-SES-1", rows.ItemFailed, 0},
		{"page", "EVT-SES-1", rows.ItemEvidence, 0}, {"other", "EVT-SES-2", rows.ItemDone, 0},
	} {
		item := news(c.id)
		item.Status, item.EventID, item.ObservedAt = c.status, ptr(c.event), later(c.observed)
		insert(t, s, item)
	}
	found, err := newsdb.EventItems(testkit.Context(t), s, "EVT-SES-1")
	must(t, err)
	same(t, ids(found), "A b late")
}

func TestDueRowsOfEachStage(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	item := func(id string, priority int16, due time.Duration, change func(*rows.Item)) rows.Item {
		i := news(id)
		i.Priority, i.NextAttemptAt = priority, later(due)
		change(&i)
		return i
	}
	unread := func(i *rows.Item) { i.Body, i.ContentHash = nil, nil }
	bodyOnly := func(i *rows.Item) { i.ContentHash = nil }
	plain := func(*rows.Item) {}
	empty := func(i *rows.Item) { i.Title, i.Body = nil, ptr("") }
	scored := func(i *rows.Item) { i.Relevance = ptr(0.0) }
	insert(t, s, news("original"))
	exec(t, s, "UPDATE tank.items SET status = 'DONE'")
	insert(t, s,
		item("fetch-b", 1, 0, unread), item("fetch-a", 1, 0, unread), item("fetch-first", 1, -time.Second, bodyOnly),
		item("fetch-low", 2, -time.Hour, unread), item("fetch-future", 1, time.Microsecond, unread),
		item("filter-b", 2, 0, plain), item("filter-a", 2, 0, empty), item("filter-c", 1, 0, plain),
		item("route-z", 1, -time.Hour, scored), item("route-B", 1, 0, scored), item("route-a", 1, 0, scored),
	)
	for _, status := range allStatuses {
		if status != rows.ItemNew {
			row := inStatus("other-"+string(status), status)
			row.DuplicateOf = nil
			if status == rows.ItemDuplicate {
				row.DuplicateOf = ptr("original")
			}
			insert(t, s, row)
		}
	}
	for _, c := range []struct {
		stage newsdb.Stage
		busy  []string
		n     int
		want  string
	}{
		{newsdb.StageFetch, nil, 10, "fetch-first fetch-a fetch-b fetch-low"},
		{newsdb.StageFetch, []string{"fetch-a", "unknown"}, 2, "fetch-first fetch-b"},
		{newsdb.StageFilter, []string{}, 10, "filter-c filter-a filter-b"},
		{newsdb.StageFilter, []string{"filter-a", "filter-b", "filter-c"}, 10, ""},
		{newsdb.StageRoute, nil, 1, "route-z"},
		{newsdb.StageRoute, []string{"route-z"}, 10, "route-B route-a"},
		{newsdb.StageRoute, nil, 0, ""},
		{newsdb.StageRoute, nil, -1, ""},
	} {
		due, err := newsdb.Due(testkit.Context(t), s, c.stage, now, c.busy, c.n)
		must(t, err)
		if ids(due) != c.want {
			t.Errorf("stage %d without %v: %s, want %s", c.stage, c.busy, ids(due), c.want)
		}
	}
	if _, err := newsdb.Due(testkit.Context(t), s, newsdb.Stage(9), now, nil, 1); err == nil {
		t.Error("an unknown stage was accepted")
	}
}

func TestDueReadsUseTheirIndex(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, content_hash, observed_at, status, next_attempt_at)
		SELECT 'old-' || i, 'S30', i, 'h' || i, $1, CASE WHEN i % 1000 = 0 THEN 'NEW' ELSE 'DONE' END, $1 FROM generate_series(1, 30000) i`, now)
	admin := testkit.Admin(t, s)
	_, err := admin.Exec(testkit.Context(t), "ANALYZE tank.items")
	must(t, err)
	var plan strings.Builder
	found, err := admin.Query(testkit.Context(t), `EXPLAIN SELECT item_id FROM tank.items
		WHERE status = 'NEW' AND content_hash IS NOT NULL AND relevance IS NULL AND next_attempt_at <= now()
			AND NOT item_id = ANY('{a}'::text[]) ORDER BY priority, next_attempt_at, item_id COLLATE "C" LIMIT 4`)
	must(t, err)
	for found.Next() {
		var line string
		must(t, found.Scan(&line))
		plan.WriteString(line + "\n")
	}
	must(t, found.Err())
	if !strings.Contains(plan.String(), "items_claim_idx") {
		t.Fatal(plan.String())
	}
}

func TestSetTextCompletesAnUnreadItemOnce(t *testing.T) {
	s := testkit.Postgres(t)
	unread := news("i")
	unread.Title, unread.Body, unread.ContentHash, unread.Attempts = ptr("Index"), nil, nil, 7
	unread.Outcome, unread.NextAttemptAt, unread.Feed = ptr("ReadTimeout"), later(-time.Hour), ptr("feed")
	insert(t, s, unread)
	read := unread
	read.Title, read.Body, read.ContentHash, read.URL = ptr("Article\x00"), ptr("Text"), ptr("h"), ptr("https://e.org/final")
	read.PublishedAt, read.PublishedPrecision, read.Relevance = ptr(now), ptr(rows.PrecisionExact), ptr(1.0)
	read.Meta = record.Record{"cms": record.Record{"slug": "x"}}
	read.ScoredAt, read.Priority, read.Feed = ptr(now), 9, ptr("another")
	for _, want := range []bool{true, false} {
		change(t, s, want, func(ctx context.Context, tx store.Tx) (bool, error) {
			return newsdb.SetText(ctx, tx, read, later(time.Minute))
		})
	}
	want := read
	want.Title, want.Attempts, want.Outcome, want.NextAttemptAt = ptr("Article"), 0, nil, later(time.Minute)
	want.ScoredAt, want.Priority, want.Feed = nil, 1, ptr("feed")
	same(t, get(t, s, "i"), want)
	read.Body = nil
	err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.SetText(ctx, tx, read, now)
		return err
	})
	if err == nil {
		t.Fatal("an item without text was accepted as complete")
	}
}
