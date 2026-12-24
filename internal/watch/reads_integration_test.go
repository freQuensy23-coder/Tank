//go:build integration

package watch

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

func TestPort_shared_selective_read_for_all_conditions_of_a_token(t *testing.T) {
	f := newFixture(t, always(record.Record{}))
	watchtest.AddWatches(t, f.env.Store,
		metric("one", "T", `{"metric":"price.close_vs_level","op":"!=","value":"unsafe-default"}`),
		metric("two", "T", `{"metric":"mt.move_class","op":"!=","value":"unsafe-default"}`))
	f.ok(hour)
	f.ok(hour.Add(time.Minute))
	reads := f.truth.Reads()
	want := []condexpr.Requirement{{Metric: "mt.move_class", Window: "W1H"}, {Metric: "price.close_vs_level", Window: "W1H"}}
	if len(reads) != 2 || !slices.Equal(reads[1].Needed, want) || reads[1].EventID != "e" {
		t.Fatalf("reads %+v", reads)
	}
	f.messages()
}

func TestASlowReadContinuesInTheBackgroundAndServesTheNextMinute(t *testing.T) {
	release := make(chan struct{})
	f := newFixture(t, func(ctx context.Context, r watchtest.Read) (record.Record, error) {
		if r.TokenID == "SLOW" {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return price("9"), nil
	})
	f.checker.single = 20 * time.Millisecond
	watchtest.AddWatches(t, f.env.Store, metric("a", "SLOW", below10), metric("b", "SLOW", below10), metric("c", "T", below10))
	ctx, cancel := context.WithCancel(testkit.Context(t))
	watchtest.Must(t, f.checker.Check(ctx, hour))
	cancel()
	f.state("a ARMED, b ARMED, c FIRED")
	f.ok(hour.Add(time.Minute))
	close(release)
	testkit.Eventually(t, time.Minute, func() bool {
		f.checker.reads.mu.Lock()
		defer f.checker.reads.mu.Unlock()
		return len(f.checker.reads.cancels) == 0
	})
	f.ok(hour.Add(2 * time.Minute))
	f.state("a FIRED, b FIRED, c FIRED")
	reads := 0
	for _, read := range f.truth.Reads() {
		if read.TokenID == "SLOW" {
			reads++
		}
	}
	if reads != 1 {
		t.Fatalf("the slow read was started %d times", reads)
	}
	if text := f.log.String(); !strings.Contains(text,
		"EVAL_CONDITIONS: market read for a still running after 0.02s; it continues in the background and serves the next minute") {
		t.Fatal(text)
	}
}

func TestEveryConditionOfASlowReadIsCheckedWhenItEnds(t *testing.T) {
	for name, expr := range map[string]string{"newest": below10, "windows": buyTwice} {
		t.Run(name, func(t *testing.T) {
			var f *fixture
			f = newFixture(t, func(context.Context, watchtest.Read) (record.Record, error) {
				testkit.Eventually(t, time.Minute, func() bool {
					return strings.Contains(f.log.String(), "market read for a still running")
				})
				truth := price("9")
				truth["spot"] = direction("BUY")["spot"]
				return truth, nil
			})
			f.checker.single = 500 * time.Millisecond
			for _, id := range []string{"a", "b"} {
				w := metric(id, "T", expr)
				w.CreatedAt = hour.Add(-10 * time.Hour)
				watchtest.AddWatches(t, f.env.Store, w)
			}
			f.ok(hour)
			f.state("a FIRED, b FIRED")
		})
	}
}

func TestReadsSlowerThanAMinuteDoNotPileUp(t *testing.T) {
	const tokens = 3 * unfinishedReads
	release := make(chan struct{})
	f := newFixture(t, func(ctx context.Context, _ watchtest.Read) (record.Record, error) {
		select {
		case <-release:
			return price("9"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	f.checker.clock, f.checker.reads.clock = clock.System{}, clock.System{}
	f.checker.batch, f.checker.single = 400*time.Millisecond, 20*time.Millisecond
	var fired []string
	for i := range tokens {
		id := "c" + count(100+i)
		fired = append(fired, id+" FIRED")
		watchtest.AddWatches(t, f.env.Store, metric(id, "T"+count(i), below10))
	}
	for minute := range 3 {
		f.ok(hour.Add(time.Duration(minute) * time.Minute))
		if started := len(f.truth.Reads()); started != unfinishedReads {
			t.Fatalf("%d reads were started by minute %d and none has ended, want %d", started, minute, unfinishedReads)
		}
	}
	close(release)
	f.checker.reads.running.Wait()
	f.checker.batch, f.checker.single = batchBudget, conditionBudget
	f.ok(hour.Add(3 * time.Minute))
	f.state(strings.Join(fired, ", "))
	if reads := len(f.truth.Reads()); reads != tokens {
		t.Fatalf("%d tokens were read %d times", tokens, reads)
	}
}

func TestAPastWindowWaitsForAFreeRead(t *testing.T) {
	var held []chan struct{}
	f := newFixture(t, func(context.Context, watchtest.Read) (record.Record, error) { return direction("BUY"), nil })
	for range unfinishedReads - 1 {
		done := make(chan struct{})
		held = append(held, done)
		f.checker.reads.cancels[&marketRead{done: done}] = func() {}
	}
	last := &marketRead{done: make(chan struct{})}
	f.truth.Answer = func(_ context.Context, r watchtest.Read) (record.Record, error) {
		if r.Moment.Cutoff.Equal(hour) {
			f.checker.reads.mu.Lock()
			defer f.checker.reads.mu.Unlock()
			f.checker.reads.cancels[last] = func() {}
		}
		return direction("BUY"), nil
	}
	w := metric("w", "T", buyTwice)
	w.CreatedAt = hour.Add(-10 * time.Hour)
	watchtest.AddWatches(t, f.env.Store, w)
	f.ok(hour)
	f.state("w ARMED")
	if !strings.Contains(f.log.String(), "EVAL_CONDITIONS: 8 market reads were already running; 1 conditions wait for the next minute") {
		t.Fatal(f.log.String())
	}
	for _, done := range append(held, last.done) {
		close(done)
	}
	f.ok(hour.Add(time.Minute))
	f.state("w FIRED")
	if reads := len(f.truth.Reads()); reads != 2 {
		t.Fatalf("two windows were read %d times", reads)
	}
}

func (f *fixture) counters(message int) record.Record {
	f.Helper()
	var payload rows.ConditionPayload
	watchtest.Must(f, json.Unmarshal(watchtest.Messages(f, f.env.Store)[message].Payload, &payload))
	return record.Map(payload.Condition, "counters")
}

func TestPort_background_read_answers_the_next_minute_at_its_own_cutoff(t *testing.T) {
	release, value := make(chan struct{}), any("11")
	f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
		if r.Moment.Cutoff.Equal(hour.Add(time.Minute)) {
			<-release
			return price("9"), nil
		}
		return price(value), nil
	})
	f.checker.single = 10 * time.Millisecond
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	f.ok(hour.Add(time.Minute))
	f.state("w ARMED")
	close(release)
	f.checker.reads.running.Wait()
	f.checker.single = conditionBudget
	f.ok(hour.Add(2 * time.Minute))
	f.state("w FIRED")
	if root := record.Map(f.counters(0), "root"); record.Str(root, "cutoff") != "2026-10-18T07:01:00Z" || len(f.truth.Reads()) != 1 {
		t.Fatalf("%v after %d reads", root, len(f.truth.Reads()))
	}
	watchtest.AddWatches(t, f.env.Store, metric("x", "T", below10))
	value = "8"
	f.ok(hour.Add(3 * time.Minute))
	if root := record.Map(f.counters(1), "root"); record.Str(root, "cutoff") != "2026-10-18T07:03:00Z" || len(f.truth.Reads()) != 2 {
		t.Fatalf("%v after %d reads", root, len(f.truth.Reads()))
	}
}

func TestPort_window_condition_is_not_served_an_older_read_cached_for_a_one_window_condition(t *testing.T) {
	release := make(chan struct{})
	boundary := hour.Add(2 * time.Hour)
	f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
		if r.Moment.Cutoff.Equal(boundary.Add(-time.Minute)) {
			<-release
		}
		return direction("BUY"), nil
	})
	f.checker.single = 10 * time.Millisecond
	two := metric("two", "T", buyTwice)
	two.CreatedAt = hour
	watchtest.AddWatches(t, f.env.Store, two,
		metric("one", "T", `{"metric":"spot.cohort.direction","window":"W1H","op":"==","value":"BUY"}`))
	f.ok(boundary.Add(-time.Minute))
	close(release)
	f.checker.reads.running.Wait()
	f.state("one ARMED, two ARMED")
	f.checker.single = conditionBudget
	f.ok(boundary)
	f.state("one FIRED, two FIRED")
	for i, key := range watchtest.Keys(t, f.env.Store) {
		want := map[string]string{"watch:one": "2026-10-18T08:59:00Z", "watch:two": "2026-10-18T09:00:00Z"}[key]
		if got := record.Str(record.Map(f.counters(i), "root"), "cutoff"); got != want {
			t.Fatalf("%s was read at %s, want %s", key, got, want)
		}
	}
}

func TestPort_production_condition_set_is_evaluated_without_restarting_cold_reads(t *testing.T) {
	var mu sync.Mutex
	cold := map[string]int{}
	warm := map[string]chan struct{}{}
	f := newFixture(t, func(ctx context.Context, r watchtest.Read) (record.Record, error) {
		mu.Lock()
		cold[r.TokenID]++
		ready, started := warm[r.TokenID]
		if !started {
			ready = make(chan struct{})
			warm[r.TokenID] = ready
		}
		mu.Unlock()
		select {
		case <-ready:
			return price("9"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	f.checker.single = 5 * time.Millisecond
	var ids []string
	for i := range 29 {
		id := "c" + strings.Repeat("0", 2-len(count(i))) + count(i)
		ids = append(ids, id+" FIRED")
		watchtest.AddWatches(t, f.env.Store, metric(id, "T"+count(i%8), below10))
	}
	f.ok(hour)
	mu.Lock()
	for _, ready := range warm {
		close(ready)
	}
	mu.Unlock()
	f.checker.reads.running.Wait()
	f.checker.single = conditionBudget
	f.ok(hour.Add(time.Minute))
	f.state(strings.Join(ids, ", "))
	for token, reads := range cold {
		if reads != 1 {
			t.Fatalf("%s was read %d times", token, reads)
		}
	}
	if len(cold) != 8 {
		t.Fatalf("%d tokens were read", len(cold))
	}
}

func TestSlowReadsOfPastWindowsAreKeptUntilTheConditionIsDecided(t *testing.T) {
	var ended chan struct{}
	f := newFixture(t, func(ctx context.Context, _ watchtest.Read) (record.Record, error) {
		select {
		case <-ended:
			return direction("BUY"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	f.checker.single = 10 * time.Millisecond
	w := metric("w", "T", `{"metric":"spot.cohort.direction","window":"W1H","op":"==","value":"BUY","persist":{"count":4}}`)
	w.CreatedAt = hour.Add(-10 * time.Hour)
	watchtest.AddWatches(t, f.env.Store, w)
	for minute := range 5 {
		ended = make(chan struct{})
		f.ok(hour.Add(time.Duration(minute) * time.Minute))
		close(ended)
		f.checker.reads.running.Wait()
	}
	f.state("w FIRED")
	if reads := len(f.truth.Reads()); reads != 4 {
		t.Fatalf("four windows were read %d times", reads)
	}
}

func TestAReadThatEndsJustBeforeTheWaitIsNotWaitedFor(t *testing.T) {
	f := newFixture(t, always(price("9")))
	rest := f.checker.order([]rows.Watch{metric("w", "T", below10)})
	key, _ := rest[0].newestRead(hour)
	done := make(chan struct{})
	close(done)
	b := batch{begun: map[truthKey]begunRead{key: {marketRead: &marketRead{done: done}, until: time.Hour}}, ends: time.Hour}
	ctx, cancel := context.WithTimeout(testkit.Context(t), 10*time.Second)
	defer cancel()
	watchtest.Must(t, f.checker.waitForAny(ctx, &b, rest, hour))
	b.begun = map[truthKey]begunRead{}
	watchtest.Must(t, f.checker.waitForAny(ctx, &b, rest, hour))
}

func TestABatchOverItsBudgetContinuesWithTheOldestNextMinute(t *testing.T) {
	f := newFixture(t, nil)
	f.truth.Answer = func(context.Context, watchtest.Read) (record.Record, error) {
		f.env.Clock.Advance(8 * time.Second)
		return price("11"), nil
	}
	f.checker.atOnce = 1
	for _, name := range []string{"a", "b", "c"} {
		watchtest.AddWatches(t, f.env.Store, metric(name, strings.ToUpper(name), below10))
	}
	f.ok(hour)
	tokens := func() (seen []string) {
		for _, read := range f.truth.Reads() {
			seen = append(seen, read.TokenID)
		}
		return seen
	}
	if !slices.Equal(tokens(), []string{"A", "B"}) ||
		!strings.Contains(f.log.String(), "EVAL_CONDITIONS budget of 15s reached; 1 of 3 conditions continue next minute") {
		t.Fatalf("reads %v, log %s", tokens(), f.log.String())
	}
	f.ok(hour.Add(time.Minute))
	if !slices.Equal(tokens(), []string{"A", "B", "C", "A"}) {
		t.Fatalf("reads %v", tokens())
	}
}

func TestAReadThatFailsInTheBackgroundIsReportedAndRepeated(t *testing.T) {
	release := make(chan struct{})
	failing := true
	f := newFixture(t, func(context.Context, watchtest.Read) (record.Record, error) {
		<-release
		if failing {
			return nil, fault.Value("secret text")
		}
		return price("9"), nil
	})
	f.checker.single = 10 * time.Millisecond
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	f.ok(hour)
	close(release)
	f.checker.reads.running.Wait()
	failing = false
	f.checker.single = conditionBudget
	f.ok(hour.Add(time.Minute))
	f.state("w FIRED")
	text := f.log.String()
	if !strings.Contains(text, "EVAL_CONDITIONS: market read for e T at 2026-10-18T07:00:00Z failed in the background (ValueError); its conditions are read again") ||
		strings.Contains(text, "secret") {
		t.Fatal(text)
	}
}

func TestClosingStopsBackgroundReads(t *testing.T) {
	stopped := make(chan struct{})
	f := newFixture(t, func(ctx context.Context, _ watchtest.Read) (record.Record, error) {
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	f.checker.single = 10 * time.Millisecond
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	f.ok(hour)
	f.checker.Close()
	<-stopped
}
