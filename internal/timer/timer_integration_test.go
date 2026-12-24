//go:build integration

package timer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const day = 24 * time.Hour

type fixture struct {
	*testing.T
	*journal
	env      *testkit.Env
	truth    *watchtest.Truth
	sessions *watchtest.Sessions
	timer    *Timer
}

func newFixture(t *testing.T, steps ...workloop.Step) *fixture {
	t.Helper()
	env := testkit.NewEnv(t)
	env.Clock.Set(noon)
	f := &fixture{T: t, journal: &journal{}, env: env, sessions: &watchtest.Sessions{Clock: env.Clock, IDs: env.IDs}}
	f.truth = &watchtest.Truth{Answer: func(context.Context, watchtest.Read) (record.Record, error) { return record.Record{}, nil }}
	f.restart(steps...)
	return f
}

func (f *fixture) restart(steps ...workloop.Step) {
	f.Helper()
	timer, err := New(Deps{
		Store: f.env.Store, Gen: f.env.Gen, Clock: f.env.Clock, Truth: f.truth, Sessions: f.sessions, Steps: steps,
		Log: slog.New(slog.NewTextHandler(f.journal, nil)),
	})
	watchtest.Must(f, err)
	f.Cleanup(timer.Close)
	f.timer = timer
}

func (f *fixture) tick(at time.Time) error {
	f.Helper()
	f.env.Clock.Set(at)
	return f.timer.Tick(testkit.Context(f), at)
}

func (f *fixture) ok(at time.Time) {
	f.Helper()
	watchtest.Must(f, f.tick(at))
}

func (f *fixture) read(want, sql string) {
	f.Helper()
	if got := watchtest.Text(f, f.env.Store, sql); got != want {
		f.Fatalf("got %q, want %q", got, want)
	}
}

func (f *fixture) watches(want string) {
	f.Helper()
	f.read(want, `SELECT coalesce(string_agg(watch_id || ' ' || status, ', ' ORDER BY watch_id), '') FROM tank.watches`)
}

func (f *fixture) events(want string) {
	f.Helper()
	f.read(want, `SELECT string_agg(event_id || ' ' || lifecycle, ', ' ORDER BY event_id) FROM tank.events`)
}

func (f *fixture) messages(want ...string) {
	f.Helper()
	if got := watchtest.Keys(f, f.env.Store); !slices.Equal(got, append([]string{}, want...)) {
		f.Fatalf("messages %q, want %q", got, want)
	}
}

func dated(kind rows.WatchKind, id, eventID string, due time.Time) rows.Watch {
	return rows.Watch{
		WatchID: id, EventID: eventID, Kind: kind, Origin: "ANALYST", Text: "name of " + id, DueAt: &due,
		ExpiresAt: due.Add(2 * time.Hour), Status: rows.WatchArmed, CreatedAt: due.Add(-day),
	}
}

func metric(id, eventID, tokenID string, until time.Time) rows.Watch {
	return rows.Watch{
		WatchID: id, EventID: eventID, TokenID: &tokenID, Kind: rows.WatchMetric, Origin: "ANALYST", Text: "rule",
		Expr: record.Record{"metric": "dc.class", "op": "==", "value": "HIGH"}, ExpiresAt: until,
		Status: rows.WatchArmed, CreatedAt: until.Add(-3 * day),
	}
}

func (f *fixture) card(eventID string, version int, created time.Time, status string, analyses ...string) {
	f.Helper()
	if analyses == nil {
		analyses = []string{}
	}
	watchtest.Exec(f, f.env.Store, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence,
	immediate, build, created_at) VALUES ($1, $2, 'FULL', 'MAJOR', '{T}', '{}', $3, '{}', false, 'b', $4)`,
		eventID, version, analyses, created)
	watchtest.Exec(f, f.env.Store, `INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id,
	card_version, status, created_at) VALUES ('OUT', 'CARD', $1, -100, (SELECT count(*) + 1 FROM tank.telegram_messages), $2, $3, $4, $5)`,
		rows.TelegramKeyCard(eventID, int32(version)), eventID, version, status, created)
}

func (f *fixture) call(id, eventID, tokenID string, opened time.Time) {
	f.Helper()
	price := pydec.MustParse("270.50")
	watchtest.Must(f, f.env.Store.InTx(testkit.Context(f), func(ctx context.Context, tx store.Tx) error {
		_, err := eventsdb.OpenCall(ctx, tx, rows.Call{
			CallID: id, EventID: eventID, TokenID: tokenID, CardVersion: 1, OpenedAt: opened, EntryPrice: &price,
		})
		return err
	}))
}

func strict(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	watchtest.Must(t, decoder.Decode(into))
}

func TestADayOfFakeTime(t *testing.T) {
	var closing []time.Time
	f := newFixture(t, workloop.Step{Name: "sessions", Every: 5 * time.Minute, Run: func(_ context.Context, now time.Time) error {
		closing = append(closing, now)
		return nil
	}})
	start := noon.Add(-12 * time.Hour)
	f.env.Clock.Set(start)
	watchtest.AddEvent(t, f.env.Store, "busy", start)
	watchtest.AddEvent(t, f.env.Store, "quiet", start.Add(-7*day+9*time.Hour))
	f.card("busy", 1, start.Add(-day), "SENT")
	f.call("call", "busy", "T", start.Add(-7*day+3*time.Hour))
	watchtest.AddWatches(t, f.env.Store,
		dated(rows.WatchReview, "review", "busy", start.Add(5*time.Hour+30*time.Second)),
		dated(rows.WatchMilestone, "stone", "busy", start.Add(6*time.Hour)),
		metric("rule", "busy", "T", start.Add(2*day)))
	f.truth.Answer = func(_ context.Context, r watchtest.Read) (record.Record, error) {
		class := "LOW"
		if !r.Moment.Cutoff.Before(start.Add(10 * time.Hour)) {
			class = "HIGH"
		}
		return record.Record{"data_confidence": record.Record{"class": class}}, nil
	}
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload)
VALUES ('T', 'UNLOCKS', '', $1, '{}')`, start.Add(-8*day))
	appeared := map[string]string{}
	for minute := range 24 * 60 {
		at := start.Add(time.Duration(minute) * time.Minute)
		f.ok(at)
		for _, key := range watchtest.Keys(t, f.env.Store) {
			if _, known := appeared[key]; !known {
				appeared[key] = at.Format("15:04")
			}
		}
		for name, sql := range map[string]string{
			"closed":  `SELECT CASE WHEN lifecycle = 'CLOSED' THEN 'x' ELSE '' END FROM tank.events WHERE event_id = 'quiet'`,
			"deleted": `SELECT CASE WHEN count(*) = 0 THEN 'x' ELSE '' END FROM tank.supply_obs`,
		} {
			if _, known := appeared[name]; !known && watchtest.Text(t, f.env.Store, sql) != "" {
				appeared[name] = at.Format("15:04")
			}
		}
	}
	want := map[string]string{
		"deleted": "02:00", "call-expired:call": "03:00", "watch:review": "05:01", "watch:stone": "06:00",
		"watch:stone:missed": "08:00", "closed": "09:00", "watch:rule": "10:00",
	}
	if len(appeared) != len(want) {
		t.Fatalf("got %v", appeared)
	}
	for name, at := range want {
		if appeared[name] != at {
			t.Errorf("%s at %q, want %q", name, appeared[name], at)
		}
	}
	if len(closing) != 288 || f.log() != "" {
		t.Fatalf("%d runs of the added step, log %s", len(closing), f.log())
	}
	f.watches("review FIRED, rule FIRED, stone EXPIRED")
	f.events("busy OPEN, quiet CLOSED")
}

func TestAReviewAsksItsQuestion(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "r", "e", noon.Add(30*time.Second)))
	f.ok(noon.Add(45 * time.Second))
	f.messages()
	f.ok(noon.Add(time.Minute + 5*time.Second))
	f.ok(noon.Add(2 * time.Minute))
	f.messages("watch:r")
	sent := watchtest.Messages(t, f.env.Store)[0]
	var payload rows.ConditionPayload
	strict(t, sent.Payload, &payload)
	if payload.Kind != "CONDITION_FIRED" || payload.EventID != "e" || payload.WatchID != "r" || payload.TokenID != nil ||
		payload.ReviewAt != "2026-10-18T12:00:30Z" || payload.ReviewQuestion != "name of r" || sent.Priority != 1 ||
		record.Str(payload.Condition, "status") != "FIRED" || record.Str(payload.Condition, "fired_at") != "2026-10-18T12:01:00Z" ||
		record.Path(payload.Condition, "expr", "review_question") != "name of r" {
		t.Fatalf("%+v", payload)
	}
}

func TestAReviewOfAnEndedEventIsCancelledAndAnOldOneExpires(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"gone", "open"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
	}
	watchtest.Exec(t, f.env.Store, `UPDATE tank.events SET lifecycle = 'INVALIDATED' WHERE event_id = 'gone'`)
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "a", "gone", noon.Add(day)),
		dated(rows.WatchReview, "b", "open", noon.Add(-2*time.Hour)), dated(rows.WatchReview, "c", "open", noon.Add(day)))
	f.ok(noon)
	f.watches("a CANCELLED, b EXPIRED, c ARMED")
	f.messages()
}

func TestAMilestoneSendsTwoMessages(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchMilestone, "m", "e", noon.Add(time.Minute)),
		dated(rows.WatchMilestone, "confirmed", "e", noon.Add(time.Minute)), dated(rows.WatchMilestone, "late", "e", noon.Add(-3*time.Hour)))
	f.ok(noon)
	f.watches("confirmed ARMED, late EXPIRED, m ARMED")
	f.ok(noon.Add(time.Minute))
	f.watches("confirmed FIRED, late EXPIRED, m FIRED")
	watchtest.Exec(t, f.env.Store, `UPDATE tank.watches SET status = 'CONFIRMED' WHERE watch_id = 'confirmed'`)
	f.restart()
	f.ok(noon.Add(121*time.Minute - time.Second))
	f.watches("confirmed CONFIRMED, late EXPIRED, m FIRED")
	f.ok(noon.Add(121 * time.Minute))
	f.ok(noon.Add(122 * time.Minute))
	f.watches("confirmed CONFIRMED, late EXPIRED, m EXPIRED")
	f.messages("watch:late:missed", "watch:confirmed", "watch:m", "watch:m:missed")
	sent := watchtest.Messages(t, f.env.Store)
	for i, text := range map[int]string{
		2: "Verify outcome against the scheduled official source; retain a quote. Mark a missed window explicitly.",
		3: "Milestone verification window elapsed without accepted resolution. Re-score; verify source outcome. " +
			"Timer expiry is not evidence that the source milestone failed.",
	} {
		var payload rows.MilestonePayload
		strict(t, sent[i].Payload, &payload)
		if payload.Kind != "MILESTONE" || payload.Instruction != text || payload.Milestone != "name of m" || payload.WatchID != "m" ||
			payload.EventID != "e" || payload.Outcome != nil || !payload.VerificationRequired || payload.Quotes == nil ||
			payload.Evidence == nil || sent[i].Priority != 1 {
			t.Fatalf("%+v", payload)
		}
	}
}

func TestAMilestoneOfAMergedEventReportsToTheSurvivor(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"absorbed", "survivor"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
	}
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchMilestone, "m", "absorbed", noon))
	merging, release, merged := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testkit.Context(t)
	go func() {
		merged <- f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			_, err := eventsdb.Merge(ctx, tx, "survivor", "absorbed")
			close(merging)
			<-release
			return err
		})
	}()
	<-merging
	ticked := make(chan error, 1)
	go func() { ticked <- f.timer.Tick(ctx, noon) }()
	f.waitForLock()
	close(release)
	watchtest.Must(t, <-merged)
	watchtest.Must(t, <-ticked)
	sent := watchtest.Messages(t, f.env.Store)
	if len(sent) != 1 || sent[0].EventID != "survivor" || sent[0].Key != "watch:m" || !strings.Contains(string(sent[0].Payload), `"event_id":"survivor"`) {
		t.Fatalf("%+v", sent)
	}
}

func (f *fixture) waitForLock() {
	f.Helper()
	admin := testkit.Admin(f, f.env.Store)
	testkit.Eventually(f, 10*time.Second, func() bool {
		var waiting bool
		err := admin.QueryRow(testkit.Context(f), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		watchtest.Must(f, err)
		return waiting
	})
}

func TestAnExpiredCallIsClosedWithItsMessage(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.card("e", 1, noon.Add(-7*day), "SENT")
	f.call("old", "e", "T", noon.Add(-7*day))
	f.call("young", "e", "U", noon.Add(-7*day+time.Second))
	f.ok(noon)
	f.ok(noon.Add(time.Second))
	f.read("old EXPIRED 2026-10-18 12:00:00, young open", `SELECT string_agg(call_id || ' ' || coalesce(closed_by || ' ' ||
	to_char(closed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS'), 'open'), ', ' ORDER BY call_id) FROM tank.calls`)
	f.messages("call-expired:old")
	var payload rows.CallPayload
	strict(t, watchtest.Messages(t, f.env.Store)[0].Payload, &payload)
	want := record.Record{
		"call_id": "old", "event_id": "e", "token_id": "T", "status": "OPEN", "opened_by_version": 1.0,
		"opened_at": "2026-10-11T12:00:00Z", "entry_ref_price": "270.50", "invalidation_price": nil,
	}
	if payload.Kind != "CALL_EXPIRED" || !record.Equal(payload.Call, want) {
		t.Fatalf("%+v", payload)
	}
}

func TestACallClosedByAnExitMeanwhileSendsNothing(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.card("e", 1, noon.Add(-8*day), "SENT")
	f.call("c", "e", "T", noon.Add(-8*day))
	closing, release, exited := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testkit.Context(t)
	go func() {
		exited <- f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			if _, err := eventsdb.Lock(ctx, tx, "e"); err != nil {
				return err
			}
			_, err := eventsdb.CloseCall(ctx, tx, "e", "T", "EXIT", noon)
			close(closing)
			<-release
			return err
		})
	}()
	<-closing
	ticked := make(chan error, 1)
	go func() { ticked <- f.timer.Tick(ctx, noon) }()
	f.waitForLock()
	close(release)
	watchtest.Must(t, <-exited)
	watchtest.Must(t, <-ticked)
	f.read("EXIT", "SELECT closed_by FROM tank.calls")
	f.messages()
}

func TestOneFailingEventDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
		f.card(id, 1, noon.Add(-8*day), "SENT")
		f.call("call-"+id, id, "T", noon.Add(-8*day))
		watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "r-"+id, id, noon), dated(rows.WatchMilestone, "s-"+id, id, noon))
	}
	f.sessions.Refuse("a", true)
	if err := f.tick(noon); !errors.Is(err, watchtest.ErrRefused) {
		t.Fatal(err)
	}
	f.messages("watch:r-b", "watch:r-c", "watch:s-b", "watch:s-c", "call-expired:call-b", "call-expired:call-c")
	f.read("call-a", "SELECT string_agg(call_id, ',') FROM tank.calls WHERE closed_at IS NULL")
	for _, name := range []string{"reviews", "milestones", "calls"} {
		if !strings.Contains(f.log(), name+" maintenance failed; next tick will retry") {
			t.Fatal(f.log())
		}
	}
	f.sessions.Refuse("a", false)
	f.ok(noon.Add(time.Minute))
	f.messages("watch:r-b", "watch:r-c", "watch:s-b", "watch:s-c", "call-expired:call-b", "call-expired:call-c",
		"watch:r-a", "watch:s-a", "call-expired:call-a")
}

func TestTwoTimersSendEveryMessageOnce(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.card("e", 1, noon.Add(-8*day), "SENT")
	f.call("c", "e", "T", noon.Add(-8*day))
	watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "r", "e", noon), dated(rows.WatchMilestone, "s", "e", noon))
	first := f.timer
	f.restart()
	results := make(chan error, 2)
	ctx := testkit.Context(t)
	for _, timer := range []*Timer{first, f.timer} {
		go func() { results <- timer.Tick(ctx, noon) }()
	}
	for range 2 {
		watchtest.Must(t, <-results)
	}
	keys := watchtest.Keys(t, f.env.Store)
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"call-expired:c", "watch:r", "watch:s"}) {
		t.Fatalf("messages %q", keys)
	}
}

func TestAnEventClosesSevenDaysAfterItsLastActivity(t *testing.T) {
	old, late := noon.Add(-8*day), noon.Add(-7*day+time.Minute)
	for name, prepare := range map[string]func(f *fixture){
		"news": func(f *fixture) {
			watchtest.Exec(f, f.env.Store, "UPDATE tank.events SET last_news_at = $1", late)
		},
		"newest card": func(f *fixture) { f.card("e", 1, old, "SENT"); f.card("e", 2, late, "SENT") },
		"closed call": func(f *fixture) {
			f.card("e", 1, old, "SENT")
			f.call("c", "e", "T", old)
			watchtest.Exec(f, f.env.Store, "UPDATE tank.calls SET closed_at = $1, closed_by = 'EXIT'", late)
		},
		"fired watch": func(f *fixture) {
			w := metric("w", "e", "T", noon)
			w.Status, w.FiredAt = rows.WatchFired, &late
			watchtest.AddWatches(f, f.env.Store, w)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			watchtest.AddEvent(t, f.env.Store, "e", old)
			prepare(f)
			f.ok(noon)
			f.events("e OPEN")
			f.ok(noon.Add(time.Minute))
			f.events("e CLOSED")
		})
	}
}

func TestAnEventWithOpenWorkStaysOpen(t *testing.T) {
	f := newFixture(t)
	old := noon.Add(-9 * day)
	for _, id := range []string{"call", "card", "milestone", "plain", "rule"} {
		watchtest.AddEvent(t, f.env.Store, id, old)
	}
	watchtest.AddEvent(t, f.env.Store, "ended", old)
	watchtest.Exec(t, f.env.Store, "UPDATE tank.events SET lifecycle = 'INVALIDATED' WHERE event_id = 'ended'")
	f.card("call", 1, old, "SENT")
	f.call("c", "call", "T", noon.Add(-6*day))
	f.card("card", 1, old, "PENDING")
	fired := dated(rows.WatchMilestone, "m", "milestone", noon.Add(-time.Hour))
	fired.Status, fired.FiredAt = rows.WatchFired, &old
	watchtest.AddWatches(t, f.env.Store, fired, metric("w", "rule", "T", noon.Add(day)))
	f.ok(noon)
	f.events("call OPEN, card OPEN, ended INVALIDATED, milestone OPEN, plain CLOSED, rule OPEN")
}

func TestClosingChecksTheEventAgainUnderItsLock(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon.Add(-8*day))
	changing, release, changed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testkit.Context(t)
	go func() {
		changed <- f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			locked, err := eventsdb.Lock(ctx, tx, "e")
			if err != nil {
				return err
			}
			event := locked["e"]
			event.LastNewsAt = noon
			err = eventsdb.Save(ctx, tx, event)
			close(changing)
			<-release
			return err
		})
	}()
	<-changing
	ticked := make(chan error, 1)
	go func() { ticked <- f.timer.Tick(ctx, noon) }()
	f.waitForLock()
	close(release)
	watchtest.Must(t, <-changed)
	watchtest.Must(t, <-ticked)
	f.events("e OPEN")
}

func (f *fixture) analysis(id, eventID, tokenID string, created time.Time) {
	f.Helper()
	watchtest.Exec(f, f.env.Store, `INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
VALUES ($1, $2, $3, $4, $5, '{}', 'b')`, id, eventID, tokenID, created.Add(-time.Hour), created)
}

func TestAnalysesAreRepeatedAtTheSameCutoff(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	for i, token := range []string{"BAD", "GOOD", "SEEN"} {
		f.analysis("an-"+token, "e", token, noon.Add(-10*time.Minute))
		finished := noon.Add(time.Duration(i-3) * time.Minute)
		if token == "SEEN" {
			finished = noon.Add(-11 * time.Minute)
		}
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at, backfill_status, backfill_finished_at) VALUES ('e', $1, $2, $2, 1, $3, 'COMPLETE', $4)`,
			token, noon.Add(-time.Hour), noon.Add(day), finished)
	}
	f.truth.Repeat = func(_ context.Context, _, tokenID string, _ time.Time) error {
		if tokenID == "BAD" {
			return fault.Value("secret text")
		}
		f.analysis("again", "e", tokenID, noon)
		return nil
	}
	if err := f.tick(noon); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
	f.ok(noon.Add(time.Minute))
	f.ok(noon.Add(2 * time.Minute))
	repeats := f.truth.Repeats()
	if len(repeats) != 2 || repeats[0].TokenID != "BAD" || repeats[1].TokenID != "GOOD" ||
		!repeats[1].Cutoff.Equal(noon.Add(-70*time.Minute)) || strings.Contains(f.log(), "secret") {
		t.Fatalf("%+v, log %s", repeats, f.log())
	}
	f.restart()
	if err := f.tick(noon.Add(3 * time.Minute)); fault.KindOf(err) != "ValueError" || len(f.truth.Repeats()) != 3 {
		t.Fatalf("%v, %+v", err, f.truth.Repeats())
	}
}

func TestDeletionKeepsWhatIsStillNeeded(t *testing.T) {
	f := newFixture(t)
	night := noon.Add(-10 * time.Hour)
	old, young := night.Add(-90*day-time.Second), night.Add(-90*day+time.Hour)
	for _, id := range []string{"e", "other"} {
		watchtest.AddEvent(t, f.env.Store, id, night)
	}
	f.analysis("shown", "e", "T", old)
	f.analysis("unused", "e", "T", old)
	f.analysis("young", "e", "T", young)
	f.card("other", 1, old, "SENT", "x", "shown")
	for id, closed := range map[string]*time.Time{"s-old": &old, "s-young": &young, "s-open": nil, "s-failed": &old} {
		status := map[string]string{"s-open": "OPEN", "s-failed": "FAILED"}[id]
		if status == "" {
			status = "CLOSED"
		}
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, closed_at,
	sheet_revisions, model, prompt_version) VALUES ($1, $2, $3, $3, $4, '{}', 'm', 'p')`, id, status, old, closed)
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.agent_messages (session_id, seq, kind, content, created_at)
SELECT $1, n, 'ASSISTANT', '{}', $2::timestamptz FROM generate_series(1, 1500) n`, id, old)
	}
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload) VALUES
	('T', 'UNLOCKS', '', $1, '{}'), ('U', 'UNLOCKS', '', $2, '{}'), ('T', 'EXCHANGE_INVENTORY', '', $1, '{}'),
	('U', 'EXCHANGE_INVENTORY', '', $3, '{}')`, night.Add(-8*day), night.Add(-6*day), old)
	for token, expired := range map[string]time.Time{"OLD": old, "YOUNG": young} {
		watchtest.Exec(t, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at) VALUES ('e', $1, $2, $2, 1, $2)`, token, expired)
	}
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.feeds (source_id, feed, cursor, reported_errors) VALUES
	('S', 'a', '{}', '{"old": "2026-07-19", "edge": "2026-07-20"}'), ('S', 'b', '{}', '{"old": "2026-07-19"}'), ('S', 'c', '{}', '{}')`)
	state := `SELECT concat_ws(' | ', (SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses),
	(SELECT string_agg(DISTINCT session_id, ',' ORDER BY session_id) FROM tank.agent_messages),
	(SELECT string_agg(token_id || ' ' || kind, ',' ORDER BY token_id, kind) FROM tank.supply_obs),
	(SELECT string_agg(token_id, ',' ORDER BY token_id) FROM tank.capture_targets),
	(SELECT string_agg(reported_errors::text, ',' ORDER BY feed) FROM tank.feeds))`
	before := watchtest.Text(t, f.env.Store, state)
	f.ok(night.Add(-time.Second))
	f.read(before, state)
	f.ok(night)
	after := `shown,young | s-failed,s-open,s-young | T EXCHANGE_INVENTORY,U UNLOCKS | YOUNG | {"edge": "2026-07-20"},{},{}`
	f.read(after, state)
	f.analysis("unused", "e", "T", old)
	f.ok(night.Add(time.Hour))
	f.read("shown,unused,young", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
	f.ok(night.Add(day))
	f.read("shown", "SELECT string_agg(analysis_id, ',' ORDER BY analysis_id) FROM tank.token_analyses")
}

func TestAFailedDeletionIsRepeatedNextMinuteAndDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	f.analysis("unused", "e", "T", noon.Add(-91*day))
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload)
VALUES ('T', 'UNLOCKS', '', $1, '{}')`, noon.Add(-8*day))
	admin := testkit.Admin(t, f.env.Store)
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.token_analyses RENAME TO hidden"); err != nil {
		t.Fatal(err)
	}
	if err := f.timer.steps[6].Run(testkit.Context(t), noon); err == nil {
		t.Fatal("the deletion must fail")
	}
	f.read("0", "SELECT count(*)::text FROM tank.supply_obs")
	if _, err := admin.Exec(testkit.Context(t), "ALTER TABLE tank.hidden RENAME TO token_analyses"); err != nil {
		t.Fatal(err)
	}
	f.ok(noon.Add(time.Minute))
	f.read("0", "SELECT count(*)::text FROM tank.token_analyses")
}
