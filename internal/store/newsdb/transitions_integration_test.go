//go:build integration

package newsdb_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestEachTransitionStartsOnlyFromItsOwnStatus(t *testing.T) {
	at := later(time.Minute)
	unread := func(i *rows.Item) { i.ContentHash = nil }
	unscored := func(i *rows.Item) { i.Relevance = nil }
	for name, c := range map[string]struct {
		from    rows.ItemStatus
		prepare func(*rows.Item)
		run     func(ctx context.Context, tx store.Tx) (bool, error)
		want    func(*rows.Item)
	}{
		"SetText": {
			rows.ItemNew, unread,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				item := news("i")
				item.Meta = record.Record{"a": "b"}
				item.Relevance = ptr(0.9)
				return newsdb.SetText(ctx, tx, item, at)
			},
			func(i *rows.Item) {
				i.ContentHash, i.Outcome, i.Attempts, i.NextAttemptAt = ptr("hash-i"), nil, 0, at
			},
		},
		"SetDuplicate": {
			rows.ItemNew, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.SetDuplicate(ctx, tx, "i", "original")
			},
			func(i *rows.Item) {
				i.Status, i.DuplicateOf, i.Outcome = rows.ItemDuplicate, ptr("original"), nil
			},
		},
		"FilterOut": {
			rows.ItemNew, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) { return newsdb.FilterOut(ctx, tx, "i") },
			func(i *rows.Item) { i.Status, i.Outcome = rows.ItemFilteredOut, ptr("BELOW_CUTOFF") },
		},
		"GiveToAgent": {
			rows.ItemNew, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.GiveToAgent(ctx, tx, "i", "SES-2", rows.Route{Decision: "NEW_SESSION"})
			},
			func(i *rows.Item) {
				i.Status, i.SessionID, i.Outcome, i.Attempts = rows.ItemWithAgent, ptr("SES-2"), nil, 0
				i.Route = &rows.Route{Decision: "NEW_SESSION", Reanalysis: 1}
			},
		},
		"Finish done": {
			rows.ItemWithAgent, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.Finish(ctx, tx, "i", rows.ItemDone, "NO_EVENT: ad\x00")
			},
			func(i *rows.Item) { i.Status, i.Outcome = rows.ItemDone, ptr("NO_EVENT: ad") },
		},
		"Finish done without outcome": {
			rows.ItemWithAgent, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.Finish(ctx, tx, "i", rows.ItemDone, "")
			},
			func(i *rows.Item) { i.Status, i.Outcome = rows.ItemDone, nil },
		},
		"Finish failed": {
			rows.ItemWithAgent, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.Finish(ctx, tx, "i", rows.ItemFailed, "AGENT_INCOMPLETE")
			},
			func(i *rows.Item) { i.Status, i.Outcome = rows.ItemFailed, ptr("AGENT_INCOMPLETE") },
		},
		"SetOutcome": {
			rows.ItemDone, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return newsdb.SetOutcome(ctx, tx, "i", "ASSESSMENT_INCOMPLETE")
			},
			func(i *rows.Item) { i.Outcome = ptr("ASSESSMENT_INCOMPLETE") },
		},
		"Recapture": {
			rows.ItemDuplicate, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) { return newsdb.Recapture(ctx, tx, "i", at) },
			func(i *rows.Item) {
				i.Status, i.DuplicateOf, i.Outcome, i.Route, i.Attempts, i.NextAttemptAt = rows.ItemNew, nil, nil, nil, 0, at
				i.Meta = record.Record{"a": "b", "recaptured": true}
			},
		},
		"Reopen": {
			rows.ItemFailed, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) { return newsdb.Reopen(ctx, tx, "i", 2, at) },
			func(i *rows.Item) {
				i.Status, i.SessionID, i.Outcome, i.Attempts, i.NextAttemptAt = rows.ItemNew, nil, nil, 0, at
				i.Route = &rows.Route{Reanalysis: 2}
			},
		},
		"Later": {
			rows.ItemNew, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) { return true, newsdb.Later(ctx, tx, "i", at) },
			func(i *rows.Item) { i.NextAttemptAt = at },
		},
		"BackToNew": {
			rows.ItemWithAgent, nil,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return true, newsdb.BackToNew(ctx, tx, []string{"i", "unknown"}, at)
			},
			func(i *rows.Item) {
				i.Status, i.SessionID, i.Outcome, i.Attempts, i.NextAttemptAt = rows.ItemNew, nil, nil, 0, at
			},
		},
		"AddScore": {
			rows.ItemNew, unscored,
			func(ctx context.Context, tx store.Tx) (bool, error) {
				return true, newsdb.AddScore(ctx, tx, "i", newsdb.Score{Relevance: ptr(0.505), Now: at})
			},
			func(i *rows.Item) {
				i.Relevance, i.ScoredAt, i.Outcome, i.Attempts, i.NextAttemptAt = ptr(0.505), ptr(at), nil, 0, at
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := testkit.Postgres(t)
			session(t, s, "SES-1")
			session(t, s, "SES-2")
			insert(t, s, news("original"))
			for _, status := range allStatuses {
				item := inStatus("i", status)
				if c.prepare != nil {
					c.prepare(&item)
				}
				insert(t, s, item)
				before := get(t, s, "i")
				want := before
				if status == c.from {
					c.want(&want)
				}
				inTx(t, s, func(ctx context.Context, tx store.Tx) error {
					changed, err := c.run(ctx, tx)
					if err == nil && !changed && status == c.from {
						t.Errorf("%s refused %s", name, status)
					}
					if err == nil && changed && status != c.from && !slices.Contains([]string{"Later", "BackToNew", "AddScore"}, name) {
						t.Errorf("%s reported a change of %s", name, status)
					}
					return err
				})
				same(t, get(t, s, "i"), want)
				_, err := testkit.Admin(t, s).Exec(testkit.Context(t), "DELETE FROM tank.items WHERE item_id = 'i'")
				must(t, err)
			}
		})
	}
}

func TestAReopenedItemWithATextIsNeverFilteredAgain(t *testing.T) {
	s := testkit.Postgres(t)
	scored, unscored, unread := news("scored"), news("unscored"), news("unread")
	scored.Relevance, unread.ContentHash = ptr(0.7), nil
	for _, item := range []rows.Item{scored, unscored, unread} {
		item.Status = rows.ItemFailed
		insert(t, s, item)
		change(t, s, true, func(ctx context.Context, tx store.Tx) (bool, error) {
			return newsdb.Reopen(ctx, tx, item.ItemID, 1, now)
		})
	}
	same(t, get(t, s, "scored").Relevance, ptr(0.7))
	same(t, get(t, s, "unscored").Relevance, ptr(1.0))
	if get(t, s, "unread").Relevance != nil {
		t.Fatal("an item without a text skipped the filter")
	}
}

func TestWrongTargetsAreRefused(t *testing.T) {
	s := testkit.Postgres(t)
	for name, run := range map[string]func(ctx context.Context, tx store.Tx) error{
		"finish": func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.Finish(ctx, tx, "i", rows.ItemNew, "")
			return err
		},
		"outcome": func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.SetOutcome(ctx, tx, "i", "x")
			return err
		},
		"stage": func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.Fail(ctx, tx, "i", "x", newsdb.Stage(9), 0, now)
			return err
		},
	} {
		if err := s.InTx(testkit.Context(t), run); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestScoresAddUpAndTheFirstScoreStays(t *testing.T) {
	s := testkit.Postgres(t)
	item := news("i")
	item.Attempts, item.Outcome = 2, ptr("ReadTimeout")
	insert(t, s, item)
	add := func(score newsdb.Score) rows.Item {
		t.Helper()
		must(t, newsdb.AddScore(testkit.Context(t), s, "i", score))
		return get(t, s, "i")
	}
	got := add(newsdb.Score{Calls: 1, TokensIn: 100, TokensOut: 5, Now: later(time.Second)})
	if got.Relevance != nil || got.Attempts != 2 || *got.Outcome != "ReadTimeout" || !got.ScoredAt.Equal(later(time.Second)) {
		t.Fatalf("a failed call changed the step: %+v", got)
	}
	got = add(newsdb.Score{Relevance: ptr(0.35), Calls: 1, TokensIn: 200, TokensOut: 6, Now: later(2 * time.Second)})
	if *got.Relevance != 0.35 || got.Attempts != 0 || got.Outcome != nil {
		t.Fatalf("%+v", got)
	}
	got = add(newsdb.Score{Relevance: ptr(0.9), Calls: 3, TokensIn: 30, TokensOut: 3, Now: later(3 * time.Second)})
	if *got.Relevance != 0.35 || got.ScoringCalls != 5 || got.ScoringTokensIn != 330 || got.ScoringTokensOut != 14 {
		t.Fatalf("%+v", got)
	}
	got = add(newsdb.Score{Now: later(time.Hour)})
	if !got.ScoredAt.Equal(later(3 * time.Second)) {
		t.Fatal("no call was made, but the time of the latest one moved")
	}
}

func TestAnUnscoredItemIsNotFilteredOut(t *testing.T) {
	s := testkit.Postgres(t)
	insert(t, s, news("i"))
	change(t, s, false, func(ctx context.Context, tx store.Tx) (bool, error) { return newsdb.FilterOut(ctx, tx, "i") })
}

func TestFailuresWaitLongerAndEndAtTheLimit(t *testing.T) {
	s := testkit.Postgres(t)
	unread, scored := news("fetch"), news("route")
	unread.ContentHash, unread.ObservedAt = nil, now.Add(-48*time.Hour)
	scored.Relevance = ptr(1.0)
	insert(t, s, unread, news("filter"), scored)
	delays := []time.Duration{15, 30, 60, 120, 240, 480, 900, 900}
	for _, c := range []struct {
		id    string
		stage newsdb.Stage
		limit int
		final rows.ItemStatus
	}{
		{"fetch", newsdb.StageFetch, 200, rows.ItemFailed},
		{"filter", newsdb.StageFilter, 30, rows.ItemExpired},
		{"route", newsdb.StageRoute, 30, rows.ItemExpired},
	} {
		fail := func(stage newsdb.Stage, retryAfter time.Duration) rows.ItemStatus {
			t.Helper()
			var status rows.ItemStatus
			inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
				status, err = newsdb.Fail(ctx, tx, c.id, "ReadTimeout", stage, retryAfter, now)
				return err
			})
			return status
		}
		for _, other := range []newsdb.Stage{newsdb.StageFetch, newsdb.StageFilter, newsdb.StageRoute} {
			if other != c.stage && fail(other, 0) != "" {
				t.Errorf("%s failed in stage %d", c.id, other)
			}
		}
		for n := 1; n < c.limit; n++ {
			if status := fail(c.stage, 0); status != rows.ItemNew {
				t.Fatalf("%s is %s after failure %d", c.id, status, n)
			}
			item := get(t, s, c.id)
			wait := delays[min(n, len(delays))-1] * time.Second
			if int(item.Attempts) != n || *item.Outcome != "ReadTimeout" || !item.NextAttemptAt.Equal(later(wait)) {
				t.Fatalf("%s failure %d: attempts %d, due %s", c.id, n, item.Attempts, item.NextAttemptAt)
			}
		}
		if status := fail(c.stage, 0); status != c.final || get(t, s, c.id).Status != c.final {
			t.Fatalf("%s is %s after failure %d", c.id, status, c.limit)
		}
		if status := fail(c.stage, 0); status != "" || int(get(t, s, c.id).Attempts) != c.limit {
			t.Fatalf("a settled item failed again: %s", status)
		}
	}
}

func TestAFastWindowDoesNotUseUpTheTwoDaysOfAnArticle(t *testing.T) {
	s := testkit.Postgres(t)
	unread := news("i")
	unread.ContentHash, unread.ObservedAt = nil, now.Add(-47*time.Hour)
	insert(t, s, unread)
	for n, at := range []time.Time{now, now.Add(time.Hour)} {
		if n == 0 {
			if _, err := s.Exec(testkit.Context(t), `UPDATE tank.items SET attempts = 500`); err != nil {
				t.Fatal(err)
			}
		}
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			status, err := newsdb.Fail(ctx, tx, "i", "ReadTimeout", newsdb.StageFetch, 0, at)
			if want := []rows.ItemStatus{rows.ItemNew, rows.ItemFailed}[n]; status != want {
				t.Errorf("%s after %s", status, at.Sub(unread.ObservedAt))
			}
			return err
		})
	}
}

func TestRetryAfterOnlyMakesTheWaitLonger(t *testing.T) {
	s := testkit.Postgres(t)
	insert(t, s, news("i"))
	for _, c := range []struct{ asked, want time.Duration }{
		{time.Second, 15 * time.Second},
		{90*time.Second + 500*time.Millisecond, 90*time.Second + 500*time.Millisecond},
		{48 * time.Hour, 24 * time.Hour},
		{-time.Hour, 2 * time.Minute},
	} {
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.Fail(ctx, tx, "i", "HTTPStatusError", newsdb.StageFilter, c.asked, now)
			return err
		})
		if due := get(t, s, "i").NextAttemptAt; !due.Equal(later(c.want)) {
			t.Errorf("asked %s, waits %s", c.asked, due.Sub(now))
		}
	}
}

func TestClearOutcomeKeepsReasonsAndItemsWithoutAReading(t *testing.T) {
	s := testkit.Postgres(t)
	outcomes := map[string]string{
		"failed": "SESSION_FAILED", "unassessed": "ASSESSMENT_INCOMPLETE", "rejected": "NO_EVENT: ad",
		"unread": "SESSION_FAILED", "not-asked": "SESSION_FAILED",
	}
	for id, outcome := range outcomes {
		item := news(id)
		item.Status, item.Outcome = rows.ItemDone, ptr(outcome)
		insert(t, s, item)
		if id != "unread" {
			reading(t, s, id)
		}
	}
	unfinished := news("with-agent")
	unfinished.Status, unfinished.Outcome = rows.ItemWithAgent, ptr("SESSION_FAILED")
	insert(t, s, unfinished)
	reading(t, s, "with-agent")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return newsdb.ClearOutcome(ctx, tx, []string{"with-agent", "unread", "unassessed", "rejected", "failed"})
	})
	for id, outcome := range outcomes {
		got := get(t, s, id).Outcome
		cleared := id == "failed" || id == "unassessed"
		if cleared != (got == nil) || got != nil && *got != outcome {
			t.Errorf("%s has %v", id, got)
		}
	}
	if get(t, s, "with-agent").Outcome == nil {
		t.Error("an unfinished item was changed")
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return newsdb.ClearOutcome(ctx, tx, nil) })
}

func TestItemsFollowTheirSession(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	session(t, s, "SES-2")
	for i, id := range []string{"c", "b", "a", "read"} {
		item := news(id)
		item.Status, item.SessionID = rows.ItemWithAgent, ptr("SES-1")
		if i == 0 {
			item.ObservedAt = later(-time.Hour)
		}
		if id == "read" {
			item.Status = rows.ItemDone
		}
		insert(t, s, item)
	}
	list := func(session string, status rows.ItemStatus) string {
		t.Helper()
		found, err := newsdb.SessionItems(testkit.Context(t), s, session, status)
		must(t, err)
		return ids(found)
	}
	same(t, list("SES-1", rows.ItemWithAgent), "c a b")
	same(t, list("SES-1", ""), "c a b read")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return newsdb.MoveToSession(ctx, tx, []string{"b", "a"}, "SES-2")
	})
	same(t, list("SES-2", rows.ItemWithAgent), "a b")
	same(t, list("SES-1", ""), "c read")
}

func TestManyItemsAreLockedInOneOrder(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	session(t, s, "SES-2")
	var forward []string
	for i := range 40 {
		id := string(rune('A'+i/26)) + string(rune('a'+i%26))
		item := news(id)
		item.Status, item.SessionID = rows.ItemWithAgent, ptr("SES-1")
		insert(t, s, item)
		forward = append(forward, id)
	}
	backward := slices.Clone(forward)
	slices.Reverse(backward)
	var group sync.WaitGroup
	for i := range 8 {
		order := forward
		if i%2 == 1 {
			order = backward
		}
		group.Go(func() {
			for range 10 {
				err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
					return newsdb.MoveToSession(ctx, tx, order, "SES-2")
				})
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
}

func TestOneOfTwoWritersSettlesAnItem(t *testing.T) {
	s := testkit.Postgres(t)
	session(t, s, "SES-1")
	item := news("i")
	item.Relevance = ptr(1.0)
	insert(t, s, item)
	results := make(chan bool, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		ok, err := newsdb.GiveToAgent(ctx, tx, "i", "SES-1", rows.Route{Decision: "NEW_SESSION"})
		if err != nil || !ok {
			t.Fatalf("%v %v", ok, err)
		}
		go func() {
			var changed bool
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
				changed, err = newsdb.FilterOut(ctx, tx, "i")
				return err
			})
			if err != nil {
				t.Error(err)
			}
			results <- changed
		}()
		waitForLocks(t, s, 1)
		return nil
	})
	if <-results || get(t, s, "i").Status != rows.ItemWithAgent {
		t.Fatal("the second writer changed a settled item")
	}
}
