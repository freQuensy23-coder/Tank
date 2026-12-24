//go:build integration

package newsdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func feed(t *testing.T, s *store.Store, sourceID, name string) rows.Feed {
	t.Helper()
	feeds, err := newsdb.Feeds(testkit.Context(t), s)
	must(t, err)
	i := slices.IndexFunc(feeds, func(f rows.Feed) bool { return f.SourceID == sourceID && f.Feed == name })
	if i < 0 {
		t.Fatalf("no feed %s %s", sourceID, name)
	}
	return feeds[i]
}

func finish(t *testing.T, s *store.Store, r newsdb.PollResult) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return newsdb.FinishPoll(ctx, tx, r) })
}

func TestLockFeedCreatesTheRowOnce(t *testing.T) {
	s := testkit.Postgres(t)
	for range 2 {
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			row, err := newsdb.LockFeed(ctx, tx, "S01", "https://e.org/rss")
			must(t, err)
			same(t, *row, rows.Feed{
				SourceID: "S01", Feed: "https://e.org/rss", Cursor: json.RawMessage("{}"),
				ReportedErrors: map[string]string{}, RecentReads: []bool{},
			})
			return nil
		})
	}
	must(t, newsdb.EnsureFeeds(testkit.Context(t), s, "S01", []string{"b", "https://e.org/rss", "a"}))
	must(t, newsdb.EnsureFeeds(testkit.Context(t), s, "S02", nil))
	feeds, err := newsdb.Feeds(testkit.Context(t), s)
	must(t, err)
	var names []string
	for _, f := range feeds {
		names = append(names, f.Feed)
	}
	same(t, names, []string{"a", "b", "https://e.org/rss"})
}

func TestFinishPollWritesTheWholeResult(t *testing.T) {
	s := testkit.Postgres(t)
	must(t, newsdb.EnsureFeeds(testkit.Context(t), s, "S01", []string{"f", "other"}))
	must(t, newsdb.StartPoll(testkit.Context(t), s, "S01", "f", now))
	finish(t, s, newsdb.PollResult{
		SourceID: "S01", Feed: "f", Now: later(time.Second), OK: true, Cursor: json.RawMessage(`{"etag":"a\u0000b"}`),
		ReportedErrors: map[string]string{"k": "2026-12-24"}, NotBefore: ptr(later(time.Hour)),
	})
	want := rows.Feed{
		SourceID: "S01", Feed: "f", Cursor: json.RawMessage(`{"etag": "ab"}`),
		ReportedErrors: map[string]string{"k": "2026-12-24"}, LastPollAt: ptr(now), NotBefore: ptr(later(time.Hour)),
		LastOkAt: ptr(later(time.Second)), RecentReads: []bool{true},
	}
	same(t, feed(t, s, "S01", "f"), want)

	finish(t, s, newsdb.PollResult{SourceID: "S01", Feed: "f", Now: later(time.Minute), LastError: ptr("Read\x00Timeout")})
	want.LastError, want.NotBefore, want.RecentReads = ptr("ReadTimeout"), nil, []bool{true, false}
	same(t, feed(t, s, "S01", "f"), want)

	finish(t, s, newsdb.PollResult{
		SourceID: "S01", Feed: "f", Now: later(time.Hour), OK: true, ReportedErrors: map[string]string{},
	})
	want.LastError, want.ReportedErrors, want.LastOkAt = nil, map[string]string{}, ptr(later(time.Hour))
	want.RecentReads = []bool{true, false, true}
	same(t, feed(t, s, "S01", "f"), want)
	if other := feed(t, s, "S01", "other"); other.LastPollAt != nil || other.LastOkAt != nil {
		t.Fatal("another feed changed")
	}
}

func TestAFeedWithoutARowIsAnError(t *testing.T) {
	s := testkit.Postgres(t)
	missing := func(err error) {
		t.Helper()
		var kinded fault.Kinded
		if !errors.As(err, &kinded) || kinded.ErrorKind() != string(fault.RuntimeError) {
			t.Fatalf("got %v", err)
		}
	}
	missing(newsdb.StartPoll(testkit.Context(t), s, "S01", "f", now))
	missing(s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return newsdb.FinishPoll(ctx, tx, newsdb.PollResult{SourceID: "S01", Feed: "f", Now: now})
	}))
}

func TestTheLastFiftyReadsAreKept(t *testing.T) {
	s := testkit.Postgres(t)
	must(t, newsdb.EnsureFeeds(testkit.Context(t), s, "S01", []string{"f"}))
	var want []bool
	for i := range 53 {
		ok := i%3 == 0
		want = append(want, ok)
		if i%2 == 0 {
			must(t, newsdb.AddRead(testkit.Context(t), s, "S01", "f", ok))
		} else {
			finish(t, s, newsdb.PollResult{SourceID: "S01", Feed: "f", Now: now, OK: ok})
		}
	}
	same(t, feed(t, s, "S01", "f").RecentReads, want[3:])
}

func TestRaiseFastDuringAPollSurvivesFinishPoll(t *testing.T) {
	s := testkit.Postgres(t)
	ctx := testkit.Context(t)
	must(t, newsdb.EnsureFeeds(ctx, s, "S01", []string{"a", "b"}))
	must(t, newsdb.EnsureFeeds(ctx, s, "S02", []string{"a"}))
	raise := func(until time.Time, sources ...string) {
		t.Helper()
		inTx(t, s, func(ctx context.Context, tx store.Tx) error { return newsdb.RaiseFast(ctx, tx, sources, until) })
	}
	before := feed(t, s, "S01", "a")
	if before.FastUntil != nil {
		t.Fatal("fast without a reason")
	}
	raise(later(2*time.Hour), "S01", "S99")
	finish(t, s, newsdb.PollResult{SourceID: "S01", Feed: "a", Now: now, OK: true, Cursor: before.Cursor})
	raise(later(time.Hour), "S01")
	raise(later(3 * time.Hour))
	for _, name := range []string{"a", "b"} {
		same(t, feed(t, s, "S01", name).FastUntil, ptr(later(2*time.Hour)))
	}
	if feed(t, s, "S02", "a").FastUntil != nil {
		t.Fatal("another source became fast")
	}
}

func TestRaiseFastWaitsForAPollThatIsBeingFinished(t *testing.T) {
	s := testkit.Postgres(t)
	must(t, newsdb.EnsureFeeds(testkit.Context(t), s, "S01", []string{"a", "b", "c"}))
	var group sync.WaitGroup
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.LockFeed(ctx, tx, "S01", "b")
		must(t, err)
		for i := range 4 {
			group.Go(func() {
				err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
					return newsdb.RaiseFast(ctx, tx, []string{"S01"}, later(time.Duration(i+1)*time.Hour))
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		waitForLocks(t, s, 4)
		return newsdb.FinishPoll(ctx, tx, newsdb.PollResult{SourceID: "S01", Feed: "b", Now: now, OK: true})
	})
	group.Wait()
	for _, name := range []string{"a", "b", "c"} {
		same(t, feed(t, s, "S01", name).FastUntil, ptr(later(4*time.Hour)))
	}
	if feed(t, s, "S01", "b").LastOkAt == nil {
		t.Fatal("the poll was lost")
	}
}

func waitForLocks(t *testing.T, s *store.Store, n int) {
	t.Helper()
	admin := testkit.Admin(t, s)
	testkit.Eventually(t, 10*time.Second, func() bool {
		var waiting int
		err := admin.QueryRow(testkit.Context(t), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		return err == nil && waiting >= n
	})
}
