//go:build integration

package truth

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func anchorOf(cutoff time.Time) time.Time { return cutoff.Add(-4 * time.Hour) }

func refusal(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || err.Error() != text {
		t.Fatalf("got %v, want %s", err, text)
	}
}

func TestAnAnalysisIsCalculatedStoredAndReturned(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	w.fill(cutoff, anchorOf(cutoff))
	found, err := w.Compute(ctx, eventID, uni, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if found.MoveClass == nil || *found.MoveClass != "SPOT_LED_ACCUMULATION" || found.DataConfidence == nil || *found.DataConfidence != "HIGH" {
		t.Fatalf("%v %v", found.Truth["move_class"], record.Map(found.Truth, "data_confidence"))
	}
	if found.Truth["move_class"] != *found.MoveClass || record.Path(found.Truth, "data_confidence", "class") != *found.DataConfidence {
		t.Fatal("the columns differ from the document")
	}
	if found.Build != "build-7" || !found.Cutoff.Equal(cutoff) || found.EventID != eventID || found.TokenID != uni {
		t.Fatalf("%+v", found)
	}
	if anchor := record.Map(record.Map(found.Truth, "relative"), "anchor"); anchor["type"] != model.PublicAt ||
		anchor["ts"] != timeprec.ISO(anchorOf(cutoff)) || anchor["ts_prec"] != timeprec.Exact ||
		found.Truth["event_public_at"] != timeprec.ISO(anchorOf(cutoff)) || found.Truth["event_public_at_prec"] != timeprec.Exact {
		t.Fatalf("anchor %v, public %v", anchor, found.Truth["event_public_at"])
	}
	stored, err := eventsdb.Analysis(ctx, w.store, found.AnalysisID)
	if err != nil || stored == nil {
		t.Fatalf("%v %v", stored, err)
	}
	if !reflect.DeepEqual(stored, found) {
		t.Fatal("the returned analysis is not the stored one")
	}
	if len(w.capture.repaired) != 1 || !w.capture.repaired[0][0].Equal(anchorOf(cutoff).Add(-24*time.Hour)) || !w.capture.repaired[0][1].Equal(cutoff) {
		t.Fatalf("%v", w.capture.repaired)
	}
	asked := w.probe.tables()
	if slices.Contains(asked, "NOT A READ") || !slices.Equal(asked, []string{"book_summaries", "flow_bars_1m", "klines_1m", "liq_obs", "readings"}) {
		t.Fatalf("%v", asked)
	}
}

func TestTheCreationTimeIsTakenAfterTheRepairAndBeforeTheFirstRead(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	cutoff := testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	var repaired, read time.Time
	w.capture.during = func() { repaired = w.databaseTime() }
	var once sync.Once
	w.probe.hook(func(string) error {
		once.Do(func() { read = w.databaseTime() })
		return nil
	})
	found, err := w.Compute(testkit.Context(t), eventID, uni, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if !found.CreatedAt.After(repaired) || !found.CreatedAt.Before(read) {
		t.Fatalf("repaired %s, created %s, read %s", repaired, found.CreatedAt, read)
	}
}

func TestEqualRequestsAtOnceStoreOneAnalysis(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.probe.hook(func(string) error {
		once.Do(func() { close(reached) })
		<-release
		return nil
	})
	const callers = 6
	joined := make([]*calculation, callers)
	for i := range joined {
		c, err := w.runner.join(ctx, request{eventID, uni, cutoff.Add(time.Duration(i) * time.Second), contracts.Anchor{At: anchorOf(cutoff)}})
		if err != nil {
			t.Fatal(err)
		}
		if joined[i] = c; i == 0 {
			<-reached
		}
	}
	close(release)
	ids := map[string]bool{}
	for _, c := range joined {
		found, err := w.runner.await(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		ids[found.AnalysisID] = true
	}
	if n := w.count("tank.token_analyses"); n != 1 || len(ids) != 1 {
		t.Fatalf("%d analyses, %v", n, ids)
	}
}

func TestAFailedStatementIsCalculatedAgain(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	cutoff := testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	var once sync.Once
	w.probe.hook(func(query string) (err error) {
		if strings.Contains(query, "liq_obs") {
			once.Do(func() { err = errors.New("Code: 241. Memory limit exceeded") })
		}
		return err
	})
	if _, err := w.Compute(testkit.Context(t), eventID, uni, cutoff); err != nil {
		t.Fatal(err)
	}
	if n := w.count("tank.token_analyses"); n != 1 || len(w.capture.repaired) != 2 {
		t.Fatalf("%d analyses, %d repairs", n, len(w.capture.repaired))
	}
}

func TestAnAnalysisNeedsAnEventAndItsCaptureOrder(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	_, err := w.Compute(ctx, eventID, uni, cutoff)
	refusal(t, err, "Market truth event does not exist")
	w.event(anchorOf(cutoff))
	_, err = w.Compute(ctx, eventID, uni, cutoff)
	refusal(t, err, "Required durable event capture was not scheduled")
	if n := w.count("tank.token_analyses"); n != 0 || len(w.capture.repaired) != 0 {
		t.Fatalf("%d analyses, %d repairs", n, len(w.capture.repaired))
	}
}

func TestAnUnapprovedContextRuleIsRefused(t *testing.T) {
	w := newWorld(t, config.Settings{}, record.Record{"market_context_rule": "largest_move"})
	cutoff := testkit.Now()
	_, err := w.window(testkit.Context(t), uni, anchorOf(cutoff), cutoff, w.databaseTime())
	refusal(t, err, "Only the approved §5.7 normal_range market context rule is supported")
}

func TestReplayStampsAnAnalysisWithTheReplayClock(t *testing.T) {
	w := newWorld(t, config.Settings{Replay: true}, nil)
	cutoff := testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	w.clock.Advance(3 * time.Minute)
	found, err := w.Compute(testkit.Context(t), eventID, uni, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if !found.CreatedAt.Equal(testkit.Now().Add(3*time.Minute)) || len(w.capture.repaired) != 0 {
		t.Fatalf("%s, %d repairs", found.CreatedAt, len(w.capture.repaired))
	}
}

func TestAnOrderFromTheTimeOfTheStoryIsMeasuredFromWhenItWasKnown(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	known := testkit.Now().Add(-4 * time.Hour)
	w.insert(rows.Event{KnownAt: known})
	w.captured(known)
	found, err := w.Compute(testkit.Context(t), eventID, uni, testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	anchor := record.Map(record.Map(found.Truth, "relative"), "anchor")
	if anchor["type"] != "KNOWN_TO_US_AT" || anchor["ts_prec"] != timeprec.CollectionOnly || found.Truth["event_public_at"] != nil {
		t.Fatalf("%v %v", anchor, found.Truth["event_public_at"])
	}
	_, err = w.Compute(testkit.Context(t), eventID, uni, known)
	refusal(t, err, "anchor must precede cutoff")
	if n := w.count("tank.token_analyses"); n != 1 {
		t.Fatalf("%d analyses", n)
	}
}

func TestAWindowReadsOnlyWhatWasKnown(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.fill(cutoff, anchorOf(cutoff))
	raw := func(knownBy time.Time) any {
		t.Helper()
		found, err := w.window(ctx, uni, anchorOf(cutoff), cutoff, knownBy)
		if err != nil {
			t.Fatal(err)
		}
		return record.Path(found, "relative", "windows", "EVENT", "r_raw")
	}
	if got := raw(cutoff.Add(-time.Second)); got != nil {
		t.Fatalf("rows recorded later were read: %v", got)
	}
	if got := raw(cutoff); got == nil {
		t.Fatal("no return")
	}
	if n := w.count("tank.token_analyses"); n != 0 {
		t.Fatalf("%d analyses", n)
	}
	_, err := w.window(ctx, uni, cutoff, cutoff, cutoff)
	refusal(t, err, "anchor must precede cutoff")
}

func TestABenchmarkMeasuresTheLargestSpotVenue(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, end := testkit.Context(t), testkit.Now()
	start := end.Add(-time.Hour)
	for minute := end.Add(-26 * time.Hour); minute.Before(end); minute = minute.Add(time.Hour) {
		w.put(end, candle(btcBinance, minute, 100, 10))
	}
	w.put(end, candle(btcBinance, start.Add(-time.Minute), 100, 10), candle(btcBinance, end.Add(-time.Minute), 103, 10))
	found, err := w.Benchmark(ctx, []string{btcBinance}, start, end, end)
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := record.Float(found, "r_raw"); !ok || raw < 0.0299 || raw > 0.0301 || found["r_raw_venue"] != btcBinance || found["r_raw_reason"] != nil {
		t.Fatalf("%v", found)
	}
	if found, err = w.Benchmark(ctx, []string{btcBinance}, start, end, end.Add(-time.Second)); err != nil || found["r_raw"] != nil || found["r_raw_reason"] != "INCOMPLETE" {
		t.Fatalf("%v %v", found, err)
	}
}

func TestABenchmarkWithoutInstrumentsIsIncomplete(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	end := testkit.Now()
	found, err := w.Benchmark(testkit.Context(t), nil, end.Add(-time.Hour), end, end)
	if err != nil || found["r_raw"] != nil || found["r_raw_reason"] != "INCOMPLETE" || found["r_raw_venue"] != nil {
		t.Fatalf("%v %v", found, err)
	}
}

func TestAWaitingCallerLeavesWithoutStoppingTheCalculation(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	cutoff := testkit.Now()
	w.event(anchorOf(cutoff))
	w.captured(anchorOf(cutoff))
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.probe.hook(func(string) error {
		once.Do(func() { close(reached) })
		<-release
		return nil
	})
	ctx, leave := context.WithCancel(testkit.Context(t))
	left := make(chan error, 1)
	go func() {
		_, err := w.Compute(ctx, eventID, uni, cutoff)
		left <- err
	}()
	<-reached
	leave()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	testkit.Eventually(t, time.Minute, func() bool { return w.count("tank.token_analyses") == 1 })
}

func (w *world) window(ctx context.Context, tokenID string, from, cutoff, knownBy time.Time) (record.Record, error) {
	anchor := contracts.Anchor{At: from, Kind: model.KnownAt, Exact: true}
	snapshot, err := w.market.Snapshot(ctx, "", tokenID, contracts.Moment{Cutoff: cutoff, Assembled: knownBy}, &anchor)
	if err != nil {
		return nil, err
	}
	return w.measure(ctx, snapshot)
}
