//go:build integration

package eventsdb_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func fire(t *testing.T, s *store.Store, id string, now time.Time) bool {
	t.Helper()
	var fired *rows.Watch
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		fired, err = eventsdb.Fire(ctx, tx, id, now)
		return err
	})
	if fired != nil && (fired.WatchID != id || fired.Status != rows.WatchFired || !fired.FiredAt.Equal(now)) {
		t.Fatalf("%+v", fired)
	}
	return fired != nil
}

func set(t *testing.T, s *store.Store, id string, to rows.WatchStatus, from ...rows.WatchStatus) *rows.Watch {
	t.Helper()
	var changed *rows.Watch
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		changed, err = eventsdb.SetWatch(ctx, tx, id, from, to, at.Add(time.Minute))
		return err
	})
	return changed
}

func seenFalse(t *testing.T, s *store.Store, id string) bool {
	t.Helper()
	var changed bool
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		changed, err = eventsdb.ClearWatch(ctx, tx, id)
		return err
	})
	return changed
}

func consume(t *testing.T, s *store.Store, now time.Time, ids ...string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.ConsumeWatches(ctx, tx, ids, now) })
}

func live(t *testing.T, s *store.Store, kind rows.WatchKind) string {
	t.Helper()
	watches, err := eventsdb.LiveWatches(testkit.Context(t), s, kind)
	must(t, err)
	return watchIDs(watches)
}

func TestAWatchIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	first := condition("CND-B", "EVT-1", "AAVE")
	first.NeedsClear, first.FiredAt, first.ConsumedAt = true, ptr(at), ptr(at)
	second := dated(rows.WatchReview, "CND-A", "EVT-1", "why?", at)
	second.CreatedAt = at.Add(time.Second)
	third := dated(rows.WatchMilestone, "CND-a", "EVT-1", "VOTE_END", at)
	addWatches(t, s, second, third, first)
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	expect(t, "order", watchIDs(snapshot.Watches), "CND-B CND-a CND-A")
	expect(t, "expression", record.PyStr(snapshot.Watches[0].Expr["value"]), "270.0")
	snapshot.Watches[0].Expr = first.Expr
	same(t, "watches", snapshot.Watches, []rows.Watch{first, third, second})
}

func TestAConditionFiresOnce(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	again := condition("CND-2", "EVT-1", "AAVE")
	again.NeedsClear = true
	addWatches(t, s, condition("CND-1", "EVT-1", "AAVE"), again)
	expires := condition("", "", "").ExpiresAt
	expect(t, "at its end", fire(t, s, "CND-1", expires), false)
	expect(t, "fires", fire(t, s, "CND-1", expires.Add(-time.Microsecond)), true)
	expect(t, "fires again", fire(t, s, "CND-1", at), false)
	expect(t, "same condition, still true", fire(t, s, "CND-2", at), false)
	expect(t, "seen false", seenFalse(t, s, "CND-2"), true)
	expect(t, "seen false twice", seenFalse(t, s, "CND-2"), false)
	expect(t, "after it was false", fire(t, s, "CND-2", at), true)
	expect(t, "unknown watch", fire(t, s, "CND-9", at), false)
}

func TestANewDecisionReplacesItsOwnConditionsOnly(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	own := condition("CND-own", "EVT-1", "AAVE")
	own.Origin, own.Role = "ANALYST", nil
	added := condition("CND-3", "EVT-1", "AAVE")
	added.NeedsClear = true
	addWatches(t, s, condition("CND-1", "EVT-1", "AAVE"), condition("CND-2", "EVT-1", "AAVE"), own)
	fire(t, s, "CND-1", at)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		snapshot, err := eventsdb.Load(ctx, tx, "EVT-1")
		if err != nil {
			return err
		}
		for _, w := range snapshot.Watches {
			if w.Origin == "DECISION" && w.Status == rows.WatchArmed {
				if _, err := eventsdb.SetWatch(ctx, tx, w.WatchID, []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, at); err != nil {
					return err
				}
			}
		}
		if err := eventsdb.ConsumeWatches(ctx, tx, []string{"CND-1"}, at); err != nil {
			return err
		}
		return eventsdb.AddWatch(ctx, tx, added)
	})
	expect(t, "watches", text(t, s, "SELECT concat_ws(' ', watch_id, status, needs_clear, consumed_at IS NOT NULL) FROM tank.watches ORDER BY watch_id"),
		"CND-1 FIRED f t, CND-2 CANCELLED f f, CND-3 ARMED t f, CND-own ARMED f f")
}

func TestARepeatedConditionKeepsItsArmedWatch(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	own, other := condition("CND-own", "EVT-1", "AAVE"), condition("CND-uni", "EVT-1", "UNI")
	own.Origin, own.Role = "ANALYST", nil
	addWatches(t, s, own, other)
	decision := func(id, role string, value any) string {
		t.Helper()
		asked := eventdom.Condition{TokenID: "AAVE", Role: role, Text: "x", ExpiresAt: own.ExpiresAt,
			Expr: record.Record{"metric": "price.close_vs_level", "op": "<", "value": value}}
		var plan eventdom.WatchPlan
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			snapshot, err := eventsdb.Load(ctx, tx, "EVT-1")
			if err != nil {
				return err
			}
			mine := slices.DeleteFunc(snapshot.Watches, func(w rows.Watch) bool { return *w.TokenID != "AAVE" })
			plan = eventdom.Reconcile([]eventdom.Condition{asked}, mine, at)
			for _, dropped := range plan.Cancel {
				if _, err := eventsdb.SetWatch(ctx, tx, dropped, []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, at); err != nil {
					return err
				}
			}
			for _, added := range plan.Add {
				added.WatchID, added.EventID = id, "EVT-1"
				if err := eventsdb.AddWatch(ctx, tx, added); err != nil {
					return err
				}
			}
			return nil
		})
		return strings.Join(plan.Keep, " ")
	}
	expect(t, "first decision keeps", decision("CND-1", "INVALIDATION", 1e-5), "")
	expect(t, "fires", fire(t, s, "CND-1", at), true)
	expect(t, "the condition that fired is asked for again", decision("CND-2", "INVALIDATION", 1e-5), "")
	expect(t, "still true a minute later", fire(t, s, "CND-2", at), false)
	expect(t, "seen false", seenFalse(t, s, "CND-2"), true)
	expect(t, "one more decision keeps", decision("CND-3", "INVALIDATION", 1e-5), "CND-2")
	expect(t, "fires with a decision in between", fire(t, s, "CND-2", at), true)
	expect(t, "armed once more", decision("CND-4", "INVALIDATION", 1e-5), "")
	expect(t, "another condition keeps", decision("CND-5", "UPGRADE", 330.0), "")
	expect(t, "watches", text(t, s, `SELECT concat_ws(' ', watch_id, status, needs_clear) FROM tank.watches ORDER BY watch_id COLLATE "C"`),
		"CND-1 FIRED f, CND-2 FIRED f, CND-4 CANCELLED t, CND-5 ARMED f, CND-own ARMED f, CND-uni ARMED f")
}

func TestAMilestoneGoesThroughItsStates(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addWatches(t, s, dated(rows.WatchMilestone, "CND-1", "EVT-1", "VOTE_END", at), dated(rows.WatchMilestone, "CND-0", "EVT-1", "LAUNCH", at.Add(time.Hour)),
		dated(rows.WatchReview, "CND-r", "EVT-1", "q", at), condition("CND-m", "EVT-1", "AAVE"))
	expect(t, "live milestones", live(t, s, rows.WatchMilestone), "CND-1 CND-0")
	expect(t, "fires", fire(t, s, "CND-1", at), true)
	expect(t, "review fires", fire(t, s, "CND-r", at), true)
	expect(t, "a fired milestone is still live", live(t, s, rows.WatchMilestone), "CND-1 CND-0")
	expect(t, "a fired review is not", live(t, s, rows.WatchReview), "")
	expect(t, "live conditions", live(t, s, rows.WatchMetric), "CND-m")
	if set(t, s, "CND-1", rows.WatchExpired, rows.WatchArmed) != nil {
		t.Fatal("changed from a status it does not have")
	}
	expired := set(t, s, "CND-1", rows.WatchExpired, rows.WatchArmed, rows.WatchFired)
	if expired == nil || expired.Status != rows.WatchExpired || !expired.FiredAt.Equal(at) {
		t.Fatalf("%+v", expired)
	}
	if set(t, s, "CND-1", rows.WatchConfirmed, rows.WatchArmed, rows.WatchFired) != nil {
		t.Fatal("a missed milestone was confirmed")
	}
	confirmed := set(t, s, "CND-0", rows.WatchConfirmed, rows.WatchArmed, rows.WatchFired)
	if confirmed == nil || confirmed.FiredAt != nil {
		t.Fatalf("%+v", confirmed)
	}
	expect(t, "nothing is live", live(t, s, rows.WatchMilestone), "")
	if set(t, s, "CND-m", rows.WatchCancelled) != nil {
		t.Fatal("changed from no status")
	}
	if fired := set(t, s, "CND-m", rows.WatchFired, rows.WatchArmed); !fired.FiredAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("%+v", fired)
	}
}

func TestWatchesAreConsumedOnce(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	addWatches(t, s, condition("CND-1", "EVT-1", "AAVE"), condition("CND-2", "EVT-1", "UNI"),
		dated(rows.WatchMilestone, "CND-m", "EVT-1", "VOTE_END", at), dated(rows.WatchMilestone, "CND-n", "EVT-1", "LAUNCH", at))
	fire(t, s, "CND-1", at)
	set(t, s, "CND-m", rows.WatchConfirmed, rows.WatchArmed)
	untold, err := eventsdb.UntoldMilestones(ctx, s, "EVT-1")
	must(t, err)
	expect(t, "untold milestones", watchIDs(untold), "CND-m")
	consume(t, s, at)
	consume(t, s, at, "CND-1", "CND-2", "CND-m")
	consume(t, s, at.Add(time.Hour), "CND-1", "CND-2", "CND-m")
	expect(t, "consumed", text(t, s, `SELECT watch_id || ' ' || coalesce((extract(epoch FROM consumed_at - created_at))::int::text, '-') FROM tank.watches ORDER BY watch_id`),
		"CND-1 0, CND-2 -, CND-m 0, CND-n -")
	fire(t, s, "CND-n", at)
	consume(t, s, at, "CND-n")
	set(t, s, "CND-n", rows.WatchConfirmed, rows.WatchFired)
	untold, err = eventsdb.UntoldMilestones(ctx, s, "EVT-1")
	must(t, err)
	expect(t, "an outcome that came after the card", watchIDs(untold), "CND-n")
	consume(t, s, at, "CND-n")
	untold, err = eventsdb.UntoldMilestones(ctx, s, "EVT-1")
	must(t, err)
	expect(t, "told milestones", watchIDs(untold), "")
}

func TestParity_is_escalated(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	golden.Run(t, "testdata/golden/fast_sources.jsonl.gz", map[string]func(golden.Case) (any, error){
		"is_escalated": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			due, err := timeprec.ParseTime(args[0])
			if err != nil {
				return nil, err
			}
			now, err := timeprec.ParseTime(args[1])
			if err != nil {
				return nil, err
			}
			var sources []string
			status := strings.Replace(args[2].(string), "ACTIVE", "ARMED", 1)
			err = s.InTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				watch := dated(rows.WatchMilestone, "CND-"+c.Name, "EVT-1", "VOTE_END", due)
				watch.Status = rows.WatchStatus(status)
				if err := eventsdb.AddWatch(ctx, tx, watch); err != nil {
					return err
				}
				if sources, err = eventsdb.FastSources(ctx, tx, now); err != nil {
					return err
				}
				_, err = eventsdb.SetWatch(ctx, tx, watch.WatchID, []rows.WatchStatus{watch.Status}, rows.WatchCancelled, now)
				return err
			})
			return len(sources) == 1 && sources[0] == "S14", err
		},
	}, golden.CompareOptions{})
}

func TestFastSourcesAreThoseOfLiveMilestones(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	from := func(source, id string, kind rows.WatchKind) rows.Watch {
		w := dated(kind, id, "EVT-1", id, at)
		w.SourceID = &source
		return w
	}
	nameless := dated(rows.WatchMilestone, "CND-5", "EVT-1", "x", at)
	nameless.SourceID = nil
	addWatches(t, s, from("S2", "CND-1", rows.WatchMilestone), from("S1", "CND-2", rows.WatchMilestone), from("S2", "CND-3", rows.WatchMilestone),
		from("S3", "CND-4", rows.WatchReview), nameless)
	fire(t, s, "CND-2", at)
	sources, err := eventsdb.FastSources(ctx, s, at)
	must(t, err)
	expect(t, "sources", strings.Join(sources, " "), "S1 S2")
}

func TestASourceIsReadFastFromFiveMinutesBeforeTheMilestoneToItsExpiry(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	source := "S2"
	w := dated(rows.WatchMilestone, "CND-1", "EVT-1", "x", at)
	w.SourceID, w.ExpiresAt = &source, at.Add(2*time.Hour)
	addWatches(t, s, w)
	for moment, want := range map[time.Duration]string{
		-5*time.Minute - time.Microsecond: "", -5 * time.Minute: "S2", 2*time.Hour - time.Microsecond: "S2", 2 * time.Hour: "",
	} {
		sources, err := eventsdb.FastSources(ctx, s, at.Add(moment))
		must(t, err)
		expect(t, moment.String(), strings.Join(sources, " "), want)
	}
}
