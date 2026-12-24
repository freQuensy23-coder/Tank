//go:build integration

package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

var hour = time.Date(2026, time.October, 18, 7, 0, 0, 0, time.UTC)

type fixture struct {
	*testing.T
	env      *testkit.Env
	truth    *watchtest.Truth
	sessions *watchtest.Sessions
	log      *lockedBuffer
	checker  *Checker
}

type lockedBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func newFixture(t *testing.T, answer func(ctx context.Context, r watchtest.Read) (record.Record, error)) *fixture {
	t.Helper()
	env := testkit.NewEnv(t)
	f := &fixture{
		T: t, env: env, truth: &watchtest.Truth{Answer: answer}, log: &lockedBuffer{},
		sessions: &watchtest.Sessions{Clock: env.Clock, IDs: env.IDs},
	}
	f.restart()
	watchtest.AddEvent(t, env.Store, "e", hour.Add(-time.Hour))
	return f
}

func (f *fixture) restart() {
	f.Helper()
	if f.checker != nil {
		f.checker.Close()
	}
	checker, err := New(Deps{
		Store: f.env.Store, Truth: f.truth, Sessions: f.sessions, Clock: f.env.Clock,
		Log: slog.New(slog.NewTextHandler(f.log, nil)),
	})
	watchtest.Must(f, err)
	f.checker = checker
	f.Cleanup(checker.Close)
}

func (f *fixture) check(at time.Time) error {
	f.Helper()
	f.env.Clock.Set(at)
	return f.checker.Check(testkit.Context(f), at)
}

func (f *fixture) ok(at time.Time) {
	f.Helper()
	watchtest.Must(f, f.check(at))
}

func (f *fixture) state(want string) {
	f.Helper()
	got := watchtest.Text(f, f.env.Store, `SELECT coalesce(string_agg(watch_id || ' ' || status || CASE WHEN needs_clear THEN ' uncleared' ELSE '' END,
	', ' ORDER BY watch_id), '') FROM tank.watches`)
	if got != want {
		f.Fatalf("watches are %q, want %q", got, want)
	}
}

func (f *fixture) messages(want ...string) {
	f.Helper()
	if got := watchtest.Keys(f, f.env.Store); !slices.Equal(got, append([]string{}, want...)) {
		f.Fatalf("messages %q, want %q", got, want)
	}
}

func metric(id, tokenID, expr string) rows.Watch {
	parsed, err := record.DecodeRecord([]byte(expr))
	if err != nil {
		panic(err)
	}
	return rows.Watch{
		WatchID: id, EventID: "e", TokenID: &tokenID, Kind: rows.WatchMetric, Origin: eventdom.OriginDecision,
		Text: "text of " + id, Expr: parsed, ExpiresAt: hour.Add(48 * time.Hour), Status: rows.WatchArmed,
		CreatedAt: hour.Add(-30 * time.Minute),
	}
}

func direction(value any) record.Record {
	return record.Record{"spot": record.Record{"W1H": record.Record{"direction": value}}}
}

func price(value any) record.Record {
	return record.Record{"relative": record.Record{"close_1h_price": value}}
}

const (
	below10   = `{"metric":"price.close_vs_level","window":"W1H","op":"<","value":10.0}`
	buyTwice  = `{"metric":"spot.cohort.direction","window":"W1H","op":"==","value":"BUY","persist":{"count":2}}`
	fatal     = `{"metric":"event.contradiction_fatal","op":"==","value":true}`
	liveStage = `{"metric":"event.state","op":"in","value":["LIVE"]}`
)

func always(truth record.Record) func(context.Context, watchtest.Read) (record.Record, error) {
	return func(context.Context, watchtest.Read) (record.Record, error) { return truth, nil }
}

func TestAMetConditionFiresOnceWithItsMessage(t *testing.T) {
	f := newFixture(t, always(price("9.50")))
	role := "INVALIDATION"
	w := metric("w", "T", below10)
	w.Role = &role
	watchtest.AddWatches(t, f.env.Store, w)
	f.ok(hour.Add(5*time.Minute + 12*time.Second))
	f.ok(hour.Add(6 * time.Minute))
	f.state("w FIRED")
	sent := watchtest.Messages(t, f.env.Store)
	if len(sent) != 1 || sent[0].EventID != "e" || sent[0].Key != "watch:w" || sent[0].Priority != 1 || f.sessions.Wakes() != 1 {
		t.Fatalf("messages %+v, wakes %d", sent, f.sessions.Wakes())
	}
	want := `{"condition":{"cond_id":"w","counters":{"root":{"count":1,"cutoff":"2026-10-18T07:05:00Z","data_available":true,` +
		`"unavailable_reason":null,"value":"9.50","window":497863}},"created_at":"2026-10-18T06:30:00Z","event_id":"e",` +
		`"expires_at":"2026-10-20T07:00:00Z","expr":{"metric":"price.close_vs_level","op":"<","value":10.0,"window":"W1H"},` +
		`"fired_at":"2026-10-18T07:05:00Z","human_text":"text of w","last_evaluated_at":"2026-10-18T07:05:00Z",` +
		`"role":"INVALIDATION","status":"FIRED","token_id":"T"},"event_id":"e","kind":"CONDITION_FIRED","token_id":"T","watch_id":"w"}`
	if got := strings.ReplaceAll(string(sent[0].Payload), `\u003c`, "<"); got != want {
		t.Fatalf("payload\ngot  %s\nwant %s", got, want)
	}
	var typed rows.ConditionPayload
	strict := json.NewDecoder(bytes.NewReader(sent[0].Payload))
	strict.DisallowUnknownFields()
	watchtest.Must(t, strict.Decode(&typed))
	if typed.WatchID != "w" || *typed.TokenID != "T" || typed.Kind != "CONDITION_FIRED" {
		t.Fatalf("%+v", typed)
	}
	if reads := f.truth.Reads(); len(reads) != 1 || !reads[0].Moment.Cutoff.Equal(hour.Add(5*time.Minute)) ||
		!reads[0].Moment.Assembled.Equal(hour.Add(5*time.Minute+12*time.Second)) {
		t.Fatalf("reads %+v", reads)
	}
}

func TestPersistentPartsCountEachWindowOnceAcrossRestarts(t *testing.T) {
	f := newFixture(t, always(record.Record{"spot": record.Record{"W1H": record.Record{
		"direction": "BUY", "cw_breadth": record.Record{"buy": 0.8}, "exact_majority": record.Record{"buy": true},
	}}}))
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", `{"all":[`+buyTwice+`,
{"metric":"spot.cohort.cwb_buy","window":"W1H","op":">","value":0.5,"persist":{"count":3}},`+liveStage+`]}`))
	for _, at := range []time.Duration{0, 30 * time.Minute, 60 * time.Minute, 119 * time.Minute} {
		f.ok(hour.Add(at))
		f.state("w ARMED")
		f.restart()
	}
	f.ok(hour.Add(2 * time.Hour))
	f.state("w FIRED")
	var payload rows.ConditionPayload
	watchtest.Must(t, json.Unmarshal(watchtest.Messages(t, f.env.Store)[0].Payload, &payload))
	for path, windows := range map[string]int{"root0": 2, "root1": 3} {
		counter := record.Map(record.Map(payload.Condition, "counters"), path)
		if n, _ := record.Int(counter, "count"); int(n) != windows || len(record.List(counter, "history")) != windows {
			t.Fatalf("%s: %v", path, counter)
		}
	}
}

func TestAPersistentConditionFiresRightAfterAPause(t *testing.T) {
	f := newFixture(t, always(direction("BUY")))
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", buyTwice))
	f.ok(hour.Add(5 * time.Hour))
	f.state("w FIRED")
}

func TestPort_closed_hour_completion_or_correction_is_rechecked_without_double_count(t *testing.T) {
	for name, late := range map[string]any{"missing": nil, "corrected": "SELL"} {
		t.Run(name, func(t *testing.T) {
			second := late
			f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
				if r.Moment.Cutoff.Equal(hour) {
					return direction("BUY"), nil
				}
				return direction(second), nil
			})
			watchtest.AddWatches(t, f.env.Store, metric("w", "T", buyTwice))
			for _, at := range []time.Duration{0, 3 * time.Minute, time.Hour} {
				f.ok(hour.Add(at))
				f.state("w ARMED")
			}
			second = "BUY"
			f.ok(hour.Add(63 * time.Minute))
			f.state("w FIRED")
			f.messages("watch:w")
		})
	}
}

func TestPort_late_correction_of_preceding_closed_hour_cannot_false_fire(t *testing.T) {
	first := "BUY"
	f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
		if r.Moment.Cutoff.Equal(hour) {
			return direction(first), nil
		}
		return direction("BUY"), nil
	})
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", buyTwice))
	f.ok(hour)
	first = "SELL"
	f.ok(hour.Add(time.Hour))
	f.state("w ARMED")
	f.messages()
}

func TestPort_rearmed_market_watch_needs_a_clear(t *testing.T) {
	value := any("9")
	f := newFixture(t, func(context.Context, watchtest.Read) (record.Record, error) { return price(value), nil })
	w := metric("w", "T", below10)
	w.NeedsClear = true
	watchtest.AddWatches(t, f.env.Store, w)
	f.ok(hour.Add(10 * time.Minute))
	f.ok(hour.Add(61 * time.Minute))
	f.state("w ARMED uncleared")
	value = nil
	f.ok(hour.Add(62 * time.Minute))
	f.state("w ARMED uncleared")
	value = "10.5"
	f.ok(hour.Add(63 * time.Minute))
	f.state("w ARMED")
	f.messages()
	value = "9"
	f.ok(hour.Add(64 * time.Minute))
	f.state("w FIRED")
}

func TestPort_rearmed_instant_watch_fires_again_only_after_it_cleared(t *testing.T) {
	f := newFixture(t, always(record.Record{}))
	w := metric("w", "T", fatal)
	w.NeedsClear = true
	watchtest.AddWatches(t, f.env.Store, w)
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
VALUES ('i', 'S14', 'i', now(), 'WITH_AGENT')`)
	contradict := func(readingID string) {
		watchtest.Must(t, f.env.Store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
			return eventsdb.AddReading(ctx, tx, rows.Reading{
				ReadingID: readingID, EventID: "e", ItemID: "i", Link: rows.LinkOrigin, CreatedAt: hour,
				Contradictions: []rows.Contradiction{{Severity: eventdom.SeverityFatal, Text: "x"}},
			})
		}))
	}
	contradict("r1")
	f.ok(hour.Add(time.Minute))
	f.state("w ARMED uncleared")
	watchtest.Must(t, removeReadings(t, f))
	f.ok(hour.Add(2 * time.Minute))
	f.state("w ARMED")
	contradict("r2")
	f.ok(hour.Add(3 * time.Minute))
	f.state("w FIRED")
	if reads := f.truth.Reads(); len(reads) != 0 {
		t.Fatalf("an event condition read the market: %+v", reads)
	}
}

func removeReadings(t *testing.T, f *fixture) error {
	t.Helper()
	_, err := testkit.Admin(t, f.env.Store).Exec(testkit.Context(t), "DELETE FROM tank.event_items")
	return err
}

func TestPort_rearmed_persistent_watch_clears_only_on_an_observed_false_window(t *testing.T) {
	sell := map[time.Time]bool{}
	f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
		if sell[r.Moment.Cutoff] {
			return direction("SELL"), nil
		}
		return direction("BUY"), nil
	})
	w := metric("w", "T", buyTwice)
	w.NeedsClear, w.CreatedAt = true, hour.Add(10*time.Minute)
	watchtest.AddWatches(t, f.env.Store, w)
	for _, at := range []time.Duration{15 * time.Minute, 65 * time.Minute, 125 * time.Minute, 185 * time.Minute} {
		f.ok(hour.Add(at))
		f.state("w ARMED uncleared")
	}
	sell[hour.Add(4*time.Hour)] = true
	f.ok(hour.Add(245 * time.Minute))
	f.state("w ARMED")
	f.ok(hour.Add(305 * time.Minute))
	f.state("w ARMED")
	f.ok(hour.Add(365 * time.Minute))
	f.state("w FIRED")
}

func TestOnlyWindowsThatEndAfterCreationCount(t *testing.T) {
	f := newFixture(t, always(direction("BUY")))
	w := metric("w", "T", buyTwice)
	w.CreatedAt = hour
	watchtest.AddWatches(t, f.env.Store, w)
	f.ok(hour.Add(30 * time.Minute))
	if len(f.truth.Reads()) != 0 {
		t.Fatal("the window that ended at the creation was read")
	}
	f.ok(hour.Add(time.Hour))
	f.state("w ARMED")
	f.ok(hour.Add(2 * time.Hour))
	f.state("w FIRED")
}

func TestAnExpiredConditionEndsWithoutAMessage(t *testing.T) {
	f := newFixture(t, always(price("9")))
	w := metric("w", "T", below10)
	w.ExpiresAt = hour.Add(10 * time.Minute)
	watchtest.AddWatches(t, f.env.Store, w)
	f.ok(hour.Add(10 * time.Minute))
	f.state("w EXPIRED")
	f.messages()
	if len(f.truth.Reads()) != 0 {
		t.Fatal("an expired condition read the market")
	}
}

func TestOneFailingConditionDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t, func(_ context.Context, r watchtest.Read) (record.Record, error) {
		switch r.TokenID {
		case "BAD":
			return nil, fault.Value("secret text")
		case "PANIC":
			panic("secret text")
		}
		return price("9"), nil
	})
	watchtest.AddWatches(t, f.env.Store, metric("a", "BAD", below10), metric("b", "BAD", below10),
		metric("c", "PANIC", below10), metric("d", "T", `{"metric":"price.close_vs_level"}`),
		metric("e", "T", `{"metric":"price.close_vs_level","window":"1X","op":"<","value":10}`),
		metric("f", "T", `{"metric":"price.close_vs_level","op":"~","value":10}`), metric("g", "T", below10))
	err := f.check(hour)
	if err == nil || fault.KindOf(err) != "KeyError" {
		t.Fatalf("got %v", err)
	}
	f.state("a ARMED, b ARMED, c ARMED, d ARMED, e ARMED, f ARMED, g FIRED")
	reads := map[string]int{}
	for _, read := range f.truth.Reads() {
		reads[read.TokenID]++
	}
	if reads["BAD"] != 1 || reads["PANIC"] != 1 || reads["T"] != 1 {
		t.Fatalf("reads %v", reads)
	}
	text := f.log.String()
	if strings.Count(text, "a condition failed") != 6 || strings.Contains(text, "secret") ||
		!strings.Contains(text, "error=Panic") || !strings.Contains(text, "checker_integration_test.go") {
		t.Fatalf("log: %s", text)
	}
}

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
	testkit.Eventually(t, 5*time.Second, func() bool {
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

func TestABatchOverItsBudgetContinuesWithTheOldestNextMinute(t *testing.T) {
	f := newFixture(t, nil)
	f.truth.Answer = func(context.Context, watchtest.Read) (record.Record, error) {
		f.env.Clock.Advance(8 * time.Second)
		return price("11"), nil
	}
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

func TestAConditionCancelledDuringItsReadDoesNotFire(t *testing.T) {
	f := newFixture(t, nil)
	f.truth.Answer = func(ctx context.Context, _ watchtest.Read) (record.Record, error) {
		_, err := f.env.Store.Exec(ctx, "UPDATE tank.watches SET status = 'CANCELLED'")
		return price("9"), err
	}
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	f.ok(hour)
	f.state("w CANCELLED")
	f.messages()
}

func TestAConditionStaysArmedWhenItsMessageCannotBeAdded(t *testing.T) {
	f := newFixture(t, always(price("9")))
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	f.sessions.Refuse("e", true)
	if err := f.check(hour); !errors.Is(err, watchtest.ErrRefused) {
		t.Fatalf("got %v", err)
	}
	f.state("w ARMED")
	f.messages()
	f.sessions.Refuse("e", false)
	f.ok(hour.Add(time.Minute))
	f.state("w FIRED")
	f.messages("watch:w")
}

func TestTwoCheckersSendOneMessage(t *testing.T) {
	f := newFixture(t, always(price("9")))
	watchtest.AddWatches(t, f.env.Store, metric("w", "T", below10))
	other, err := New(Deps{Store: f.env.Store, Truth: f.truth, Sessions: f.sessions, Clock: f.env.Clock})
	watchtest.Must(t, err)
	defer other.Close()
	ctx := testkit.Context(t)
	results := make(chan error, 2)
	for _, checker := range []*Checker{f.checker, other} {
		go func() { results <- checker.Check(ctx, hour) }()
	}
	for range 2 {
		watchtest.Must(t, <-results)
	}
	f.state("w FIRED")
	f.messages("watch:w")
}
