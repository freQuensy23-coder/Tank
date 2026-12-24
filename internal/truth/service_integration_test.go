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

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func anchorOf(cutoff time.Time) time.Time { return cutoff.Add(-4 * time.Hour) }

func requirements(metrics ...string) []condexpr.Requirement {
	asked := make([]condexpr.Requirement, len(metrics))
	for i, metric := range metrics {
		asked[i] = condexpr.Requirement{Metric: metric, Window: "W1H"}
	}
	return asked
}

func refusal(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || err.Error() != text {
		t.Fatalf("got %v, want %s", err, text)
	}
}

func TestAnAnalysisIsCalculatedStoredAndReturned(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.event(anchorOf(cutoff), record.Record{"edge_id": "E1", "token_id": uni, "role": "DIRECT", "current": true})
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
	if got := record.Path(found.Truth, "relative", "anchor", "type"); got != "T1" {
		t.Fatalf("anchor %v", got)
	}
	stored, err := eventsdb.NewestAnalysis(ctx, w.store, eventID, uni)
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

func TestABackfillThatEndsDuringTheCalculationLeadsToARepeat(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.event(anchorOf(cutoff))
	key := w.order(anchorOf(cutoff))
	w.claim(key)
	var once sync.Once
	var ended error
	w.probe.hook(func(string) error {
		once.Do(func() { ended = w.finish(ctx, key) })
		return nil
	})
	first, err := w.Compute(ctx, eventID, uni, cutoff)
	if err != nil || ended != nil {
		t.Fatalf("%v %v", err, ended)
	}
	due, err := eventsdb.DueRefreshes(ctx, w.store, w.databaseTime())
	if err != nil || len(due) != 1 || due[0].EventID != eventID || due[0].TokenID != uni || !due[0].Cutoff.Equal(cutoff) {
		t.Fatalf("%v %v", due, err)
	}
	if err := w.Refresh(ctx, due[0].EventID, due[0].TokenID, due[0].Cutoff); err != nil {
		t.Fatal(err)
	}
	second, err := eventsdb.NewestAnalysis(ctx, w.store, eventID, uni)
	if err != nil {
		t.Fatal(err)
	}
	if second.AnalysisID == first.AnalysisID || !second.Cutoff.Equal(first.Cutoff) || !second.CreatedAt.After(first.CreatedAt) {
		t.Fatalf("%+v", second)
	}
	if due, err = eventsdb.DueRefreshes(ctx, w.store, w.databaseTime()); err != nil || len(due) != 0 {
		t.Fatalf("%v %v", due, err)
	}
	if n := w.count("tank.token_analyses"); n != 2 {
		t.Fatalf("%d analyses", n)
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
		c, err := w.runner.join(ctx, request{eventID, uni, cutoff.Add(time.Duration(i) * time.Second)}, true)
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
	w.captured(anchorOf(cutoff).Add(-time.Minute))
	_, err = w.Compute(ctx, eventID, uni, cutoff)
	refusal(t, err, "Required durable event capture was not scheduled")
	if n := w.count("tank.token_analyses"); n != 0 || len(w.capture.repaired) != 0 {
		t.Fatalf("%d analyses, %d repairs", n, len(w.capture.repaired))
	}
}

func TestAnUnapprovedContextRuleIsRefused(t *testing.T) {
	w := newWorld(t, config.Settings{}, record.Record{"market_context_rule": "largest_move"})
	cutoff := testkit.Now()
	_, err := w.Window(testkit.Context(t), uni, anchorOf(cutoff), cutoff, w.databaseTime())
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

func TestConditionsReadOnlyWhatTheyAskForAndStoreNothing(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.event(anchorOf(cutoff), record.Record{"edge_id": "E1", "token_id": uni, "role": "DIRECT", "current": true})
	w.captured(anchorOf(cutoff))
	w.fill(cutoff, anchorOf(cutoff))
	at := contracts.Moment{Cutoff: cutoff, Assembled: w.databaseTime()}
	ask := func(metrics ...string) record.Record {
		t.Helper()
		w.probe.tables()
		values, err := w.Conditions(ctx, eventID, uni, at, requirements(metrics...))
		if err != nil {
			t.Fatal(err)
		}
		return values
	}
	ask("spot.cohort.direction")
	counted := w.probe.tables()
	values := ask("spot.cohort.direction", "price.close_vs_level")
	if got := record.Path(values, "spot", "W1H", "direction"); got != "BUY" {
		t.Fatalf("direction %v", got)
	}
	if record.Path(values, "relative", "close_1h_price") == nil {
		t.Fatal("no hourly close")
	}
	if asked := w.probe.tables(); slices.Contains(asked, "book_summaries") || slices.Contains(asked, "liq_obs") || slices.Contains(asked, "NOT A READ") {
		t.Fatalf("%v, first %v", asked, counted)
	}
	values = ask("dc.class", "liq.depth_p1_vs_pre")
	if got := record.Path(values, "data_confidence", "class"); got != "HIGH" {
		t.Fatalf("%v", record.Map(values, "data_confidence"))
	}
	whole, err := w.Compute(ctx, eventID, uni, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"aggregate_depth_p1_usd", "pre_event_depth_p1_usd"} {
		if got, want := record.Path(values, "liquidity", field), record.Path(whole.Truth, "liquidity", field); got == nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %v, want %v", field, got, want)
		}
	}
	values = ask("mt.move_class", "mt.divergence_state", "price.repricing_band", "price.vs_anchor_pct")
	if values["divergence"] == nil || values["move_class"] != *whole.MoveClass || !reflect.DeepEqual(values["divergence"], whole.Truth["divergence"]) {
		t.Fatalf("%v %v", values["move_class"], values["divergence"])
	}
	if got, want := record.Path(values, "relative", "repricing_band"), record.Path(whole.Truth, "relative", "repricing_band"); got == nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("repricing band %v, want %v", got, want)
	}
	if raw, ok := record.Path(values, "relative", "windows", "EVENT", "r_raw").(float64); !ok || raw <= 0 {
		t.Fatalf("return %v", raw)
	}
	if slices.Contains(w.probe.tables(), "NOT A READ") {
		t.Fatal("a condition wrote to the series")
	}
	if n := w.count("tank.token_analyses"); n != 1 {
		t.Fatalf("%d analyses", n)
	}
}

func TestTheNewestCurrentEdgeGivesTheExpectedDirection(t *testing.T) {
	edge := func(id, role string, current bool) record.Record {
		return record.Record{"edge_id": id, "token_id": uni, "role": role, "current": current}
	}
	for name, c := range map[string]struct {
		edges []record.Record
		want  any
	}{
		"none":                            {nil, nil},
		"another token":                   {[]record.Record{{"edge_id": "E9", "token_id": btc, "role": loser}}, nil},
		"loser":                           {[]record.Record{edge("E1", loser, true)}, loser},
		"the largest identifier":          {[]record.Record{edge("E2", loser, true), edge("E1", "DIRECT", true)}, loser},
		"a current edge wins":             {[]record.Record{edge("E2", loser, false), edge("E1", "DIRECT", true)}, "BULLISH"},
		"an old edge is better than none": {[]record.Record{edge("E2", loser, false)}, loser},
	} {
		about := subject{}
		if c.edges != nil {
			about.event.Beneficiaries = &rows.Beneficiaries{Edges: c.edges}
		}
		snapshot := record.Record{}
		about.direct(snapshot, uni)
		if snapshot["expected_direction"] != c.want {
			t.Errorf("%s: %v", name, snapshot["expected_direction"])
		}
	}
}

func TestPort_test_assessment_before_a_scheduled_t0_anchors_on_t1_instead_of_failing(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	public := testkit.Now().Add(-4 * time.Hour)
	due := public.Add(2 * time.Hour)
	exact := rows.PrecisionExact
	w.insert(rows.Event{PublicAt: &public, PublicPrecision: &exact, EventTime: &due, StageVerified: true, KnownAt: public.Add(time.Minute)})
	w.captured(public)
	for _, c := range []struct {
		cutoff, anchor time.Time
		kind           string
	}{{public.Add(35 * time.Minute), public, "T1"}, {due, public, "T1"}, {due.Add(time.Hour), due, "T0"}} {
		if c.kind == "T0" {
			w.captured(due)
		}
		found, err := w.Compute(testkit.Context(t), eventID, uni, c.cutoff)
		if err != nil {
			t.Fatal(err)
		}
		if anchor := record.Map(record.Map(found.Truth, "relative"), "anchor"); anchor["type"] != c.kind || anchor["ts"] != timeprec.ISO(c.anchor) {
			t.Errorf("cutoff %s: anchor %v", c.cutoff, anchor)
		}
	}
}

func TestPort_test_assessment_calls_snapshot_with_shared_canonical_anchor(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	cutoff := testkit.Now()
	start, public := cutoff.Add(-4*time.Hour), cutoff.Add(-3*time.Hour)
	exact := rows.PrecisionExact
	w.insert(rows.Event{PublicAt: &public, PublicPrecision: &exact, EventTime: &start, KnownAt: cutoff.Add(-2 * time.Hour)})
	w.captured(public)
	found, err := w.Compute(testkit.Context(t), eventID, uni, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if got := record.Path(found.Truth, "relative", "anchor", "type"); got != "T1" {
		t.Fatalf("an unverified start is the anchor: %v", got)
	}
}

func TestPort_test_actual_service_preserves_event_public_and_anchor_precision_without_iso_inference(t *testing.T) {
	public := testkit.Now().Add(-4 * time.Hour)
	for precision, want := range map[rows.Precision]any{
		rows.PrecisionExact: "EXACT", rows.PrecisionHour: "BUCKET(1h)", rows.PrecisionDay: "BUCKET(1d)", rows.PrecisionUnknown: nil,
	} {
		w := newWorld(t, config.Settings{}, nil)
		w.insert(rows.Event{PublicAt: &public, PublicPrecision: &precision, KnownAt: public.Add(time.Minute)})
		w.captured(public)
		found, err := w.Compute(testkit.Context(t), eventID, uni, testkit.Now())
		if err != nil {
			t.Fatal(err)
		}
		anchor := record.Map(record.Map(found.Truth, "relative"), "anchor")
		if found.Truth["event_public_at"] != timeprec.ISO(public) || found.Truth["event_public_at_prec"] != want || anchor["ts_prec"] != want {
			t.Errorf("%s: public %v, anchor %v", precision, found.Truth["event_public_at_prec"], anchor)
		}
	}
}

func TestAnEventWithoutAPublicTimeIsMeasuredFromWhenItWasKnown(t *testing.T) {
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

func TestAConditionWithoutAnEventHasNoAnchor(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	cutoff := testkit.Now()
	w.fill(cutoff, anchorOf(cutoff))
	values, err := w.Conditions(testkit.Context(t), "", uni, contracts.Moment{Cutoff: cutoff, Assembled: w.databaseTime()}, requirements("spot.cohort.direction"))
	if err != nil || record.Path(values, "spot", "W1H", "direction") != "BUY" {
		t.Fatalf("%v %v", values, err)
	}
	if _, err = w.Conditions(testkit.Context(t), "EVT-2", uni, contracts.Moment{Cutoff: cutoff}, requirements("dc.class")); err == nil {
		t.Fatal("a missing event was accepted")
	}
	refusal(t, err, "Market truth event does not exist")
}

func TestAWindowReadsOnlyWhatWasKnown(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	ctx, cutoff := testkit.Context(t), testkit.Now()
	w.fill(cutoff, anchorOf(cutoff))
	raw := func(knownBy time.Time) any {
		t.Helper()
		found, err := w.Window(ctx, uni, anchorOf(cutoff), cutoff, knownBy)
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
	_, err := w.Window(ctx, uni, cutoff, cutoff, cutoff)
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
	testkit.Eventually(t, 30*time.Second, func() bool { return w.count("tank.token_analyses") == 1 })
}
