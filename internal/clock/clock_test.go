package clock_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
)

var start = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

func TestParity_new_id(t *testing.T) {
	golden.Run(t, "testdata/golden/new_id.jsonl.gz", map[string]func(golden.Case) (any, error){
		"ulid": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return clock.NewIDAt(args[0].(string), args[1].(time.Time), [10]byte(args[2].([]byte)))
		},
	}, golden.CompareOptions{})
}

func TestIDRangeErrorIsARefusal(t *testing.T) {
	_, err := clock.NewIDAt("X", time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC), [10]byte{})
	if !fault.IsRefusal(err) {
		t.Fatalf("%v is %s", err, fault.KindOf(err))
	}
}

func TestSystemIDsUseTheClockAndRandomEntropy(t *testing.T) {
	ids := clock.SystemIDs{Clock: clock.NewFake(start)}
	first, second := ids.NewID("event"), ids.NewID("event")
	if first == second || first[:14] != "EVT-01MAJNHX00" || second[:14] != first[:14] {
		t.Fatal(first, second)
	}
	if id := (clock.SystemIDs{}).NewID("JOB"); !regexp.MustCompile(`^JOB-[0-9A-HJKMNP-TV-Z]{26}$`).MatchString(id) {
		t.Fatal(id)
	}
}

func TestSequentialIDsCountUpAfterTheAliasMapping(t *testing.T) {
	ids := clock.NewSeqIDs()
	got := []string{ids.NewID("ITEM"), ids.NewID("condition-"), ids.NewID("JOB")}
	want := []string{"ITM-00000000000000000000000001", "CND-00000000000000000000000002", "JOB-00000000000000000000000003"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %s, want %s", got[i], want[i])
		}
	}
}

func TestSystemClockIsUTCInMicroseconds(t *testing.T) {
	now := clock.System{}.Now()
	if now.Location() != time.UTC || now.Nanosecond()%1000 != 0 {
		t.Fatal(now)
	}
	if first, second := (clock.System{}).Mono(), (clock.System{}).Mono(); second < first {
		t.Fatal(first, second)
	}
}

func TestSystemSleepStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (clock.System{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Millisecond)
	defer stop()
	if err := (clock.System{}).Sleep(ctx, time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{-1, 0, time.Microsecond} {
		if err := (clock.System{}).Sleep(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSystemJitterStaysInRange(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 500 {
		d := clock.System{}.Jitter(5, 8)
		if d < 5 || d > 8 {
			t.Fatal(d)
		}
		seen[d] = true
	}
	if len(seen) != 4 || (clock.System{}).Jitter(7, 7) != 7 || (clock.System{}).Jitter(7, 3) != 7 {
		t.Fatal(seen)
	}
}

func TestFakeMovesOnlyOnRequest(t *testing.T) {
	f := clock.NewFake(start.Add(1500 * time.Nanosecond))
	expect := func(now time.Time, mono time.Duration) {
		t.Helper()
		if !f.Now().Equal(now) || f.Mono() != mono {
			t.Fatalf("now %s, mono %s", f.Now(), f.Mono())
		}
	}
	expect(start.Add(time.Microsecond), 0)
	f = clock.NewFake(start)
	f.Advance(time.Minute)
	expect(start.Add(time.Minute), time.Minute)
	if err := f.Sleep(t.Context(), time.Second); err != nil {
		t.Fatal(err)
	}
	expect(start.Add(61*time.Second), 61*time.Second)
	f.Set(start.Add(2 * time.Minute))
	expect(start.Add(2*time.Minute), 2*time.Minute)
	f.Set(start)
	expect(start, 2*time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	expect(start, 2*time.Minute)
	if f.Jitter(3, 9) != 3 {
		t.Fatal("jitter of the fake clock is the low bound")
	}
}

func TestFakesAreSafeForConcurrentUse(t *testing.T) {
	f, ids := clock.NewFake(start), clock.NewSeqIDs()
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 100 {
				f.Advance(time.Second)
				_ = f.Now()
				ids.NewID("JOB")
			}
		})
	}
	group.Wait()
	if f.Mono() != 800*time.Second || ids.NewID("JOB") != "JOB-00000000000000000000000801" {
		t.Fatal(f.Mono())
	}
}

func TestClockInterfaces(t *testing.T) {
	for _, c := range []clock.Clock{clock.System{}, clock.NewFake(start)} {
		if c.Now().IsZero() {
			t.Fatal(c)
		}
	}
	for _, g := range []clock.IDGen{clock.SystemIDs{}, clock.NewSeqIDs()} {
		if _, err := json.Marshal(g.NewID("JOB")); err != nil {
			t.Fatal(err)
		}
	}
}
