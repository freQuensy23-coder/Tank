//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func change(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) error {
	t.Helper()
	return s.InTx(testkit.Context(t), fn)
}

func TestAnEventIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	want := event("EVT-1")
	want.Entities = []rows.Entity{{EntityID: "aave", Name: "Aave", Role: "SUBJECT"}, {EntityID: "x", Role: "OTHER"}}
	want.KnownAt = at.Add(-time.Hour)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Create(ctx, tx, want) })
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	same(t, "event", stored, want)

	none, err := eventsdb.Get(ctx, s, "EVT-9")
	if none != nil || err != nil {
		t.Fatalf("%v %v", none, err)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Create(ctx, tx, rows.Event{EventID: "EVT-2", Statement: "a\x00b\xed\xa0\x80", Lifecycle: rows.LifecycleOpen, KnownAt: at, LastNewsAt: at})
	})
	expect(t, "empty lists and a cleaned text",
		text(t, s, "SELECT concat_ws('|', statement, token_ids, entities) FROM tank.events WHERE event_id = 'EVT-2'"), "ab|{}|[]")
}

func TestADecisionDescribesItsStory(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	describe := func(id, statement string, tokens []string) error {
		return change(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Describe(ctx, tx, id, statement, tokens) })
	}
	for _, c := range []struct {
		tokens []string
		want   string
	}{
		{nil, "new AAVE"}, {[]string{"UNI", "CRV"}, "new UNI CRV"}, {[]string{}, "new "},
	} {
		must(t, describe("EVT-1", "ne\x00w", c.tokens))
		stored, err := eventsdb.Get(ctx, s, "EVT-1")
		must(t, err)
		expect(t, "story", stored.Statement+" "+strings.Join(stored.TokenIDs, " "), c.want)
	}
	mergeInto(t, s, "EVT-1", "EVT-2")
	if err := describe("EVT-2", "x", nil); !errors.Is(err, eventsdb.ErrMerged) {
		t.Fatal(err)
	}
	if err := describe("EVT-9", "x", nil); !errors.Is(err, eventsdb.ErrNotFound) || err.Error() != "Missing evt.events: EVT-9" {
		t.Fatal(err)
	}
}

func TestFreshNewsNeverMovesTheTimeBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	for _, c := range []struct{ now, want time.Time }{
		{at.Add(time.Hour), at.Add(time.Hour)}, {at, at.Add(time.Hour)},
	} {
		must(t, change(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.FreshNews(ctx, tx, "EVT-1", c.now) }))
		stored, err := eventsdb.Get(ctx, s, "EVT-1")
		must(t, err)
		expect(t, "last news", stored.LastNewsAt.Equal(c.want), true)
	}
	err := change(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.FreshNews(ctx, tx, "EVT-9", at) })
	if !errors.Is(err, eventsdb.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestLoadGivesTheWholeStory(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	addItem(t, s, "ITM-2", "EVT-1", at.Add(time.Minute))
	addItem(t, s, "ITM-b", "EVT-1", at)
	addItem(t, s, "ITM-A", "EVT-1", at)
	addItem(t, s, "ITM-page", "EVT-1", at)
	addItem(t, s, "ITM-other", "EVT-2", at)
	exec(t, s, "UPDATE tank.items SET status = 'EVIDENCE' WHERE item_id = 'ITM-page'")
	addSession(t, s, "SES-1", "EVT-1")
	addDecisions(t, s, decision("DEC-1", "EVT-1", "SES-1", false, at))
	later, sooner := milestone("MST-1", "EVT-1", "UNLOCK", at.Add(time.Hour)), milestone("MST-2", "EVT-1", "VOTE_END", at)
	addMilestones(t, s, later, sooner, milestone("MST-3", "EVT-2", "LAUNCH", at))
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	same(t, "event", snapshot.Event, event("EVT-1"))
	articles := ""
	for _, item := range snapshot.Articles {
		articles += item.ItemID + " "
	}
	expect(t, "articles, without pages the agent opened", articles, "ITM-A ITM-b ITM-2 ")
	same(t, "decisions", snapshot.Decisions, []eventsdb.StoryDecision{{Decision: decision("DEC-1", "EVT-1", "SES-1", false, at)}})
	same(t, "milestones", snapshot.Milestones, []rows.Milestone{sooner, later})
	if _, err := eventsdb.Load(ctx, s, "EVT-9"); !errors.Is(err, eventsdb.ErrNotFound) || err.Error() != "Missing evt.events: EVT-9" {
		t.Fatal(err)
	}
}

func TestAnAnalysisIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	want := analysis("MTA-1", "EVT-1")
	want.CreatedAt, want.MoveClass, want.DataConfidence = at.Add(time.Second), ptr("SPOT_LED"), ptr("HIGH")
	want.Truth = record.Record{"price": 14400.0, "whole": json.Number("14400"), "none": nil}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddAnalysis(ctx, tx, want) })
	stored, err := eventsdb.Analysis(ctx, s, "MTA-1")
	must(t, err)
	same(t, "analysis", stored, want)
	absent, err := eventsdb.Analysis(ctx, s, "MTA-9")
	if absent != nil || err != nil {
		t.Fatalf("%v %v", absent, err)
	}
	expect(t, "numbers", text(t, s, "SELECT concat_ws(' ', truth ->> 'price', truth ->> 'whole') FROM tank.token_analyses"), "14400.0 14400")
}

func TestLockSurvivorFollowsMerges(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3")
	mergeInto(t, s, "EVT-2", "EVT-3")
	mergeInto(t, s, "EVT-1", "EVT-2")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{"EVT-1", "EVT-2", "EVT-3"} {
			survivor, err := eventsdb.LockSurvivor(ctx, tx, id)
			must(t, err)
			expect(t, "survivor of "+id, survivor.EventID, "EVT-1")
		}
		if _, err := eventsdb.LockSurvivor(ctx, tx, "EVT-9"); !errors.Is(err, eventsdb.ErrNotFound) {
			t.Fatal(err)
		}
		locked, err := eventsdb.Lock(ctx, tx, "EVT-3", "EVT-9", "EVT-1", "EVT-1")
		must(t, err)
		expect(t, "locked events", fmt.Sprintf("%d %s %s", len(locked), locked["EVT-3"].Lifecycle, locked["EVT-1"].Lifecycle), "2 MERGED OPEN")
		locked, err = eventsdb.Lock(ctx, tx)
		expect(t, "nothing to lock", len(locked), 0)
		return err
	})
}
