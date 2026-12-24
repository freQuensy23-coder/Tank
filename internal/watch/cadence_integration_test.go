//go:build integration

package watch

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

func TestSlowReadsOfManyTokensStillCheckEveryConditionEveryMinute(t *testing.T) {
	const (
		conditions, tokens, minutes = 29, 8, 3
		scale                       = 10
	)
	for _, slow := range []time.Duration{3 * time.Second, 5 * time.Second} {
		t.Run(slow.String(), func(t *testing.T) {
			f := newFixture(t, func(ctx context.Context, _ watchtest.Read) (record.Record, error) {
				return price("11"), clock.System{}.Sleep(ctx, slow/scale)
			})
			f.checker.clock, f.checker.reads.clock = clock.System{}, clock.System{}
			f.checker.batch, f.checker.single = batchBudget/scale, conditionBudget/scale
			for i := range conditions {
				watchtest.AddWatches(t, f.env.Store, metric("c"+count(100+i), "T"+count(i%tokens), below10))
			}
			checked := 0
			for minute := range minutes {
				at := hour.Add(time.Duration(minute) * time.Minute)
				watchtest.Must(t, f.checker.Check(testkit.Context(t), at))
				for _, last := range f.checker.attempted {
					if last.Equal(at) {
						checked++
					}
				}
				f.checker.reads.running.Wait()
			}
			if checked != conditions*minutes {
				t.Errorf("reads of %s: %d of %d checks were made in their minute", slow, checked, conditions*minutes)
			}
		})
	}
}

func TestReadsThatHangDoNotKeepOtherConditionsFromTheirMinute(t *testing.T) {
	const hanging = 6
	f := newFixture(t, func(ctx context.Context, r watchtest.Read) (record.Record, error) {
		if r.TokenID < "T"+count(hanging) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return price("9"), nil
	})
	f.checker.clock, f.checker.reads.clock = clock.System{}, clock.System{}
	f.checker.batch, f.checker.single = 4*time.Second, 200*time.Millisecond
	for i := range 9 {
		watchtest.AddWatches(t, f.env.Store, metric("c"+count(i), "T"+count(i), below10))
	}
	f.ok(hour)
	f.state("c0 ARMED, c1 ARMED, c2 ARMED, c3 ARMED, c4 ARMED, c5 ARMED, c6 FIRED, c7 FIRED, c8 FIRED")
	if len(f.checker.attempted) != 9 {
		t.Fatalf("%d conditions were attempted", len(f.checker.attempted))
	}
}
