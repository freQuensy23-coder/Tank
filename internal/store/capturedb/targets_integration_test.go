//go:build integration

package capturedb_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var priorities = map[string]int16{"LOW": 1, "MATERIAL": 2, "MAJOR": 3, "STRUCTURAL_SHOCK": 4}

func TestParity_hot_set(t *testing.T) {
	golden.Run(t, "testdata/golden/hot_set.jsonl.gz", map[string]func(golden.Case) (any, error){
		"hot_set": func(c golden.Case) (any, error) { return hotSet(t, c.Args) },
	}, golden.CompareOptions{})
}

func hotSet(t *testing.T, raw []byte) (any, error) {
	var args struct {
		Events []event `json:"events"`
		Orders []struct {
			EventID string    `json:"event_id"`
			Anchor  time.Time `json:"anchor"`
			Tokens  []string  `json:"tokens"`
		} `json:"orders"`
		Calls      []protection `json:"calls"`
		Watches    []protection `json:"watches"`
		Cap        int          `json:"cap"`
		LaterCalls []protection `json:"later_calls"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	defer s.Close()
	addEvents(t, s, args.Events...)
	setCalls(t, s, args.Calls)
	addWatches(t, s, args.Watches)
	classes := map[string]int16{}
	for _, e := range args.Events {
		classes[e.ID] = 1
		if e.Class != nil {
			classes[e.ID] = priorities[*e.Class]
		}
	}
	for _, order := range args.Orders {
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			if err := capturedb.LockHotSet(ctx, tx); err != nil {
				return err
			}
			for _, token := range order.Tokens {
				target := rows.Target{EventID: order.EventID, TokenID: token, Priority: classes[order.EventID], Anchor: order.Anchor}
				if err := capturedb.SaveTarget(ctx, tx, target, now); err != nil {
					return err
				}
			}
			if _, err := capturedb.RefreshExpiry(ctx, tx, now); err != nil {
				return err
			}
			_, err := capturedb.ApplyCap(ctx, tx, args.Cap, now)
			return err
		})
	}
	kept, err := active(ctx, s, now)
	if err != nil {
		return nil, err
	}
	setCalls(t, s, args.LaterCalls)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := capturedb.RefreshExpiry(ctx, tx, now)
		return err
	})
	refreshed, err := active(ctx, s, now)
	return map[string]any{"kept": kept, "refreshed": refreshed}, err
}

func active(ctx context.Context, s *store.Store, now time.Time) ([]any, error) {
	found, err := capturedb.Active(ctx, s, now)
	slices.SortFunc(found, func(a, b rows.Target) int {
		return cmp.Or(cmp.Compare(a.TokenID, b.TokenID), cmp.Compare(a.EventID, b.EventID))
	})
	listed := []any{}
	for _, target := range found {
		var expires any
		if target.ExpiresAt != nil {
			expires = timeprec.ISO(*target.ExpiresAt)
		}
		listed = append(listed, map[string]any{
			"token_id": target.TokenID, "event_id": target.EventID, "priority": int64(target.Priority),
			"since": timeprec.ISO(target.Anchor), "expires_at": expires,
		})
	}
	return listed, err
}

func TestManyWritersLeaveFifteenTokens(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	const writers, most = 12, 15
	for i := range writers {
		addEvents(t, s, event{ID: fmt.Sprint("ev-", i), KnownAt: now})
	}
	failures := make(chan error, writers)
	var group sync.WaitGroup
	for i := range writers {
		group.Go(func() {
			for round := range 4 {
				failures <- s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					if err := capturedb.LockHotSet(ctx, tx); err != nil {
						return err
					}
					for n := range 3 {
						token := fmt.Sprintf("token-%02d", (i*7+round*5+n*11)%40)
						target := rows.Target{EventID: fmt.Sprint("ev-", i), TokenID: token, Priority: int16(1 + (i+round)%4), Anchor: now.Add(-time.Duration(i) * time.Minute)}
						if err := capturedb.SaveTarget(ctx, tx, target, now); err != nil {
							return err
						}
					}
					if _, err := capturedb.ApplyCap(ctx, tx, most, now); err != nil {
						return err
					}
					count, _, err := store.One[int64](ctx, tx, `SELECT count(DISTINCT token_id) FROM tank.capture_targets WHERE expires_at IS NULL`, nil)
					if err == nil && count > most {
						err = fmt.Errorf("%d tokens are watched", count)
					}
					return err
				})
			}
		})
	}
	go func() {
		group.Wait()
		close(failures)
	}()
	for err := range failures {
		if err != nil {
			t.Error(err)
		}
	}
	found, err := capturedb.Active(ctx, s, now)
	tokens := map[string]bool{}
	for _, target := range found {
		tokens[target.TokenID] = true
	}
	if err != nil || len(tokens) != most {
		t.Fatalf("%d tokens, %v", len(tokens), err)
	}
}

func TestASecondWriterWaitsForTheHotSet(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	order := func(token string, priority int16, held func()) error {
		return s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			if err := capturedb.LockHotSet(ctx, tx); err != nil {
				return err
			}
			if err := capturedb.SaveTarget(ctx, tx, rows.Target{EventID: "ev", TokenID: token, Priority: priority, Anchor: now}, now); err != nil {
				return err
			}
			held()
			_, err := capturedb.ApplyCap(ctx, tx, 1, now)
			return err
		})
	}
	second := make(chan error, 1)
	err := order("weak", 1, func() {
		go func() { second <- order("strong", 2, func() {}) }()
		testkit.Eventually(t, 10*time.Second, func() bool {
			waiting, _, err := store.One[int64](ctx, s, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`, nil)
			return err == nil && waiting == 1
		})
	})
	if err := errors.Join(err, <-second); err != nil {
		t.Fatal(err)
	}
	found, err := capturedb.Active(ctx, s, now)
	if err != nil || len(found) != 1 || found[0].TokenID != "strong" {
		t.Fatalf("%+v %v", found, err)
	}
}

func TestTheCapDropsWholeTokensWeakestFirst(t *testing.T) {
	s, now := testkit.Postgres(t), testkit.Now()
	addEvents(t, s, event{ID: "a", KnownAt: now}, event{ID: "b", KnownAt: now})
	for _, target := range []rows.Target{
		{EventID: "a", TokenID: "major-and-low", Priority: 1, Anchor: *at(-1)},
		{EventID: "b", TokenID: "major-and-low", Priority: 3, Anchor: *at(-9)},
		{EventID: "a", TokenID: "older", Priority: 2, Anchor: *at(-3)},
		{EventID: "b", TokenID: "older", Priority: 1, Anchor: *at(0)},
		{EventID: "a", TokenID: "newer", Priority: 2, Anchor: *at(-2)},
		{EventID: "a", TokenID: "gone", Priority: 4, Anchor: *at(0), ExpiresAt: at(-1)},
	} {
		save(t, s, target, now)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		dropped, err := capturedb.ApplyCap(ctx, tx, 2, now)
		if !slices.Equal(dropped, []string{"older"}) {
			t.Errorf("%q", dropped)
		}
		return err
	})
	for id, want := range map[string]*time.Time{"a": &now, "b": &now} {
		if got := load(t, s, id, "older"); got.ExpiresAt == nil || !got.ExpiresAt.Equal(*want) {
			t.Errorf("%+v", got)
		}
	}
	if got := load(t, s, "a", "gone"); !got.ExpiresAt.Equal(*at(-1)) {
		t.Errorf("an expired order was changed: %+v", got)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		dropped, err := capturedb.ApplyCap(ctx, tx, 2, now)
		if len(dropped) != 0 {
			t.Errorf("%q", dropped)
		}
		return err
	})
}

func TestAnOrderKeepsItsBackfillUntilTheAnchorMoves(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	if missing, err := capturedb.Target(ctx, s, "ev", "aave"); missing != nil || err != nil {
		t.Fatalf("%v %v", missing, err)
	}
	order := rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: *at(-2), ExpiresAt: at(70)}
	first := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: order.Anchor}
	save(t, s, order, now)
	if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillPending || !got.ActiveFrom.Equal(now) || !got.ExpiresAt.Equal(*at(70)) || !got.Anchor.Equal(*at(-2)) {
		t.Fatalf("%+v", got)
	}
	claim(t, s, first, true)
	claim(t, s, first, true)

	order.Priority, order.ExpiresAt = 3, nil
	save(t, s, order, *at(1))
	if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillRunning || got.Priority != 3 || got.ExpiresAt != nil || !got.ActiveFrom.Equal(now) {
		t.Fatalf("%+v", got)
	}

	order.Anchor = *at(-6)
	save(t, s, order, *at(1))
	finish(t, s, first, rows.BackfillComplete, "", false)
	if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillPending || got.BackfillFinishedAt != nil {
		t.Fatalf("%+v", got)
	}
	claim(t, s, first, false)
	second := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: order.Anchor}
	finish(t, s, second, rows.BackfillComplete, "", false)
	claim(t, s, second, true)
	finish(t, s, first, rows.BackfillComplete, "", false)
	finish(t, s, second, rows.BackfillPartial, "INCOMPLETE_VENUE_WINDOWS_EXCLUDED", true)
	finish(t, s, second, rows.BackfillComplete, "", false)
	claim(t, s, second, false)
	got := load(t, s, "ev", "aave")
	if got.BackfillStatus != rows.BackfillPartial || *got.BackfillReason != "INCOMPLETE_VENUE_WINDOWS_EXCLUDED" {
		t.Fatalf("%+v", got)
	}
	recent, _, err := store.One[bool](ctx, s, `SELECT backfill_finished_at BETWEEN now() - interval '1 minute' AND now() FROM tank.capture_targets`, nil)
	if err != nil || !recent {
		t.Fatalf("the end is not in database time: %+v %v", got, err)
	}

	save(t, s, order, *at(2))
	if again := load(t, s, "ev", "aave"); again.BackfillStatus != rows.BackfillPartial || !again.BackfillFinishedAt.Equal(*got.BackfillFinishedAt) {
		t.Fatalf("%+v", again)
	}
	order.Anchor = *at(-7)
	save(t, s, order, *at(2))
	if again := load(t, s, "ev", "aave"); again.BackfillStatus != rows.BackfillPending || again.BackfillFinishedAt != nil || again.BackfillReason != nil {
		t.Fatalf("%+v", again)
	}
}

func TestAFailedBackfillIsRepeatedWhenAskedAgain(t *testing.T) {
	s, now := testkit.Postgres(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	order := rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: now}
	key := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: now}
	fail := func() {
		claim(t, s, key, true)
		finish(t, s, key, rows.BackfillFailed, "broken\x00", true)
		if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillFailed || *got.BackfillReason != "broken" {
			t.Fatalf("%+v", got)
		}
	}
	pending := func() {
		if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillPending || got.BackfillReason != nil || got.BackfillFinishedAt != nil {
			t.Fatalf("%+v", got)
		}
	}
	askAgain := func(want bool) {
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			changed, err := capturedb.AskAgain(ctx, tx, "ev", "aave")
			if changed != want {
				t.Errorf("changed %v", changed)
			}
			return err
		})
	}
	save(t, s, order, now)
	askAgain(false)
	fail()
	save(t, s, order, now)
	pending()
	fail()
	askAgain(true)
	pending()
	askAgain(false)
	claim(t, s, key, true)
	finish(t, s, key, rows.BackfillComplete, "", true)
	askAgain(false)
	if got := load(t, s, "ev", "aave"); got.BackfillStatus != rows.BackfillComplete || got.BackfillReason != nil {
		t.Fatalf("%+v", got)
	}
}

func TestBackfillsOfEndedOrdersAreDueLast(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: *at(-100)}, event{ID: "other", KnownAt: now})
	for _, target := range []rows.Target{
		{EventID: "ev", TokenID: "ended", Priority: 4, Anchor: *at(-100), ExpiresAt: at(0)},
		{EventID: "ev", TokenID: "running", Priority: 1, Anchor: *at(-1)},
		{EventID: "other", TokenID: "newer", Priority: 2, Anchor: *at(-1), ExpiresAt: at(1)},
		{EventID: "ev", TokenID: "older", Priority: 2, Anchor: *at(-2)},
		{EventID: "ev", TokenID: "done", Priority: 4, Anchor: now},
		{EventID: "ev", TokenID: "failed", Priority: 4, Anchor: now},
	} {
		save(t, s, target, now)
	}
	key := func(token string, anchor time.Time) capturedb.TargetKey {
		return capturedb.TargetKey{EventID: "ev", TokenID: token, Anchor: anchor}
	}
	claim(t, s, key("running", *at(-1)), true)
	claim(t, s, key("done", now), true)
	finish(t, s, key("done", now), rows.BackfillComplete, "", true)
	claim(t, s, key("failed", now), true)
	finish(t, s, key("failed", now), rows.BackfillFailed, "x", true)
	due, err := capturedb.DueBackfills(ctx, s, now)
	var tokens []string
	for _, target := range due {
		tokens = append(tokens, target.TokenID)
	}
	if err != nil || !slices.Equal(tokens, []string{"newer", "older", "running", "ended"}) {
		t.Fatalf("%q %v", tokens, err)
	}
	claim(t, s, key("ended", due[3].Anchor), true)
	finish(t, s, key("ended", due[3].Anchor), rows.BackfillComplete, "", true)
}

func TestABackfillCannotFinishAsUnfinished(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	key := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: now}
	save(t, s, rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: now}, now)
	claim(t, s, key, true)
	for _, status := range []rows.BackfillStatus{rows.BackfillPending, rows.BackfillRunning, "DONE"} {
		if _, err := capturedb.FinishBackfill(ctx, s, key, status, ""); fault.KindOf(err) != "CheckViolation" {
			t.Errorf("%s: %v", status, err)
		}
	}
}

func TestTheAnchorMovesDuringTheFinish(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	order := rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: now}
	key := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: now}
	save(t, s, order, now)
	claim(t, s, key, true)
	recorded := make(chan bool, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		moved := order
		moved.Anchor = *at(-4)
		if err := capturedb.SaveTarget(ctx, tx, moved, now); err != nil {
			return err
		}
		go func() {
			done, err := capturedb.FinishBackfill(store.Detached(ctx), s, key, rows.BackfillComplete, "")
			recorded <- done || err != nil
		}()
		testkit.Eventually(t, 10*time.Second, func() bool {
			waiting, _, err := store.One[int64](store.Detached(ctx), s, `SELECT count(*) FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock'`, nil)
			return err == nil && waiting == 1
		})
		return nil
	})
	if <-recorded {
		t.Fatal("the end of the old backfill was recorded")
	}
	if got, err := capturedb.Target(ctx, s, "ev", "aave"); err != nil || got.BackfillStatus != rows.BackfillPending {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAnExpiredOrderStartsAgain(t *testing.T) {
	s, now := testkit.Postgres(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	order := rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: now, ExpiresAt: at(1)}
	save(t, s, order, now)
	order.ExpiresAt = at(5)
	save(t, s, order, *at(1))
	if got := load(t, s, "ev", "aave"); !got.ActiveFrom.Equal(*at(1)) {
		t.Fatalf("%+v", got)
	}
}

func TestExpiryFollowsCallsWatchesAndTheEvent(t *testing.T) {
	s, now := testkit.Postgres(t), testkit.Now()
	addEvents(t, s,
		event{ID: "called", KnownAt: *at(-500)}, event{ID: "watched", KnownAt: *at(-500)},
		event{ID: "known", KnownAt: *at(-1)}, event{ID: "public", KnownAt: *at(-1), PublicAt: at(-2), EventTime: at(-3)},
		event{ID: "verified", KnownAt: *at(-1), PublicAt: at(-2), EventTime: at(-3), Verified: true},
		event{ID: "vague", KnownAt: *at(-1), Verified: true}, event{ID: "old", KnownAt: *at(-73)}, event{ID: "dropped", KnownAt: now},
	)
	setCalls(t, s, []protection{{EventID: "called", TokenID: "x", Status: "OPEN"}, {EventID: "known", TokenID: "other", Status: "OPEN"}, {EventID: "dropped", TokenID: "x", Status: "OPEN"}})
	addWatches(t, s, []protection{
		{EventID: "watched", TokenID: "x", Status: "ARMED", ExpiresAt: *at(1)},
		{EventID: "known", TokenID: "x", Status: "ARMED", ExpiresAt: now},
		{EventID: "public", TokenID: "x", Status: "CANCELLED", ExpiresAt: *at(1)},
	})
	want := map[string]*time.Time{"called": nil, "watched": nil, "known": at(71), "public": at(70), "verified": at(69), "vague": at(71), "old": at(0), "dropped": at(-1)}
	for id := range want {
		expires := at(9)
		if id == "dropped" {
			expires = at(-1)
		}
		save(t, s, rows.Target{EventID: id, TokenID: "x", Priority: 1, Anchor: now, ExpiresAt: expires}, *at(-2))
	}
	refresh := func(expected int64) {
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			changed, err := capturedb.RefreshExpiry(ctx, tx, now)
			if changed != expected {
				t.Errorf("%d orders changed, want %d", changed, expected)
			}
			return err
		})
	}
	refresh(7)
	for id, expires := range want {
		got := load(t, s, id, "x").ExpiresAt
		if (got == nil) != (expires == nil) || got != nil && !got.Equal(*expires) {
			t.Errorf("%s: %v, want %v", id, got, expires)
		}
	}
	refresh(0)
}

func TestOnlyOrdersWakeCapture(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	listener := testkit.Admin(t, s)
	if _, err := listener.Exec(ctx, "LISTEN tank_capture"); err != nil {
		t.Fatal(err)
	}
	heard := func() bool {
		if _, err := s.Exec(ctx, "SELECT pg_notify('tank_capture', 'end')"); err != nil {
			t.Fatal(err)
		}
		for woken := false; ; woken = true {
			signal, err := listener.WaitForNotification(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if signal.Payload == "end" {
				return woken
			}
		}
	}
	key := capturedb.TargetKey{EventID: "ev", TokenID: "aave", Anchor: now}
	steps := []struct {
		name  string
		wakes bool
		run   func()
	}{
		{"order", true, func() { save(t, s, rows.Target{EventID: "ev", TokenID: "aave", Priority: 1, Anchor: now}, now) }},
		{"claim", false, func() { claim(t, s, key, true) }},
		{"finish", false, func() { finish(t, s, key, rows.BackfillFailed, "x", true) }},
		{"ask again", true, func() {
			inTx(t, s, func(ctx context.Context, tx store.Tx) error {
				_, err := capturedb.AskAgain(ctx, tx, "ev", "aave")
				return err
			})
		}},
	}
	for _, step := range steps {
		step.run()
		if got := heard(); got != step.wakes {
			t.Errorf("%s: capture woken %v", step.name, got)
		}
	}
}

func TestExpiredOrdersAreDeleted(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	addEvents(t, s, event{ID: "ev", KnownAt: now})
	for token, expires := range map[string]*time.Time{"open": nil, "edge": at(-10), "old": at(-11), "young": at(-9)} {
		save(t, s, rows.Target{EventID: "ev", TokenID: token, Priority: 1, Anchor: now, ExpiresAt: expires}, now)
	}
	count, err := capturedb.DeleteTargets(ctx, s, *at(-10))
	if err != nil || count != 1 {
		t.Fatalf("%d %v", count, err)
	}
	left, err := store.Collect[string](ctx, s, "SELECT token_id FROM tank.capture_targets ORDER BY token_id", pgx.NamedArgs{})
	if err != nil || !slices.Equal(left, []string{"edge", "open", "young"}) {
		t.Fatalf("%q %v", left, err)
	}
}

func claim(t *testing.T, s *store.Store, key capturedb.TargetKey, want bool) {
	t.Helper()
	claimed, err := capturedb.ClaimBackfill(testkit.Context(t), s, key)
	if err != nil || claimed != want {
		t.Fatalf("claimed %v, %v", claimed, err)
	}
}

func finish(t *testing.T, s *store.Store, key capturedb.TargetKey, status rows.BackfillStatus, reason string, want bool) {
	t.Helper()
	recorded, err := capturedb.FinishBackfill(testkit.Context(t), s, key, status, reason)
	if err != nil || recorded != want {
		t.Fatalf("recorded %v, %v", recorded, err)
	}
}
