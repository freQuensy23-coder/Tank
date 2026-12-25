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

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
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
		"deleted": "02:00", "watch:review": "05:01", "watch:stone": "06:00",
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
	source := "S14"
	m := dated(rows.WatchMilestone, "m", "e", noon.Add(time.Minute))
	m.SourceID = &source
	watchtest.AddWatches(t, f.env.Store, m,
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
	if missed := string(sent[3].Payload); !strings.Contains(missed, `"due_at":"2026-10-18T12:01:00Z"`) || !strings.Contains(missed, `"source_id":"S14"`) {
		t.Fatalf("the missed message does not say when and where: %s", missed)
	}
	for i, text := range map[int]string{
		2: "Verify outcome against the scheduled official source; retain a quote. Mark a missed window explicitly.",
		3: "Milestone verification window elapsed without accepted resolution. Verify the outcome at its source and report it. " +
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
	testkit.Eventually(f, time.Minute, func() bool {
		var waiting bool
		err := admin.QueryRow(testkit.Context(f), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		watchtest.Must(f, err)
		return waiting
	})
}

func TestAnOldOpenCallIsLeftAloneAndDoesNotHoldItsEvent(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon.Add(-8*day))
	f.card("e", 1, noon.Add(-8*day), "SENT")
	f.call("c", "e", "T", noon.Add(-8*day))
	f.ok(noon)
	f.messages()
	f.read("open", "SELECT coalesce(closed_by, 'open') FROM tank.calls")
	f.events("e CLOSED")
}

func TestOneFailingEventDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
		watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "r-"+id, id, noon), dated(rows.WatchMilestone, "s-"+id, id, noon))
	}
	f.sessions.Refuse("a", true)
	if err := f.tick(noon); !errors.Is(err, watchtest.ErrRefused) {
		t.Fatal(err)
	}
	f.messages("watch:r-b", "watch:r-c", "watch:s-b", "watch:s-c")
	for _, name := range []string{"reviews", "milestones"} {
		if !strings.Contains(f.log(), name+" maintenance failed; next tick will retry") {
			t.Fatal(f.log())
		}
	}
	f.sessions.Refuse("a", false)
	f.ok(noon.Add(time.Minute))
	f.messages("watch:r-b", "watch:r-c", "watch:s-b", "watch:s-c", "watch:r-a", "watch:s-a")
}

func TestTwoTimersSendEveryMessageOnce(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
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
	if !slices.Equal(keys, []string{"watch:r", "watch:s"}) {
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
	for _, id := range []string{"card", "milestone", "plain", "rule"} {
		watchtest.AddEvent(t, f.env.Store, id, old)
	}
	watchtest.AddEvent(t, f.env.Store, "ended", old)
	watchtest.Exec(t, f.env.Store, "UPDATE tank.events SET lifecycle = 'INVALIDATED' WHERE event_id = 'ended'")
	f.card("card", 1, old, "PENDING")
	fired := dated(rows.WatchMilestone, "m", "milestone", noon.Add(-time.Hour))
	fired.Status, fired.FiredAt = rows.WatchFired, &old
	watchtest.AddWatches(t, f.env.Store, fired, metric("w", "rule", "T", noon.Add(day)))
	f.ok(noon)
	f.events("card OPEN, ended INVALIDATED, milestone OPEN, plain CLOSED, rule OPEN")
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

func TestConditionsThatCanNeverBeMetAreCancelledAtTheStart(t *testing.T) {
	f := newFixture(t)
	f.timer.steps = nil
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	old, own, fired := metric("old", "e", "T", noon.Add(day)), metric("own", "e", "T", noon.Add(day)), metric("fired", "e", "T", noon.Add(day))
	old.Origin, own.Origin, fired.Origin = eventdom.OriginDecision, eventdom.OriginAnalyst, eventdom.OriginDecision
	fired.Status, fired.FiredAt = rows.WatchFired, &noon
	band := metric("band", "e", "T", noon.Add(day))
	band.Origin = eventdom.OriginAnalyst
	band.Expr = record.Record{"all": []any{
		record.Record{"metric": "mt.move_class", "op": "==", "value": "UNKNOWN"},
		record.Record{"metric": "price.repricing_band", "op": "==", "value": "NOT_REPRICED"},
	}}
	watchtest.AddWatches(t, f.env.Store, band, old, own, fired)
	stop := start(t, f.timer)
	testkit.Eventually(t, time.Minute, func() bool {
		return watchtest.Text(t, f.env.Store, `SELECT status FROM tank.watches WHERE watch_id = 'old'`) == "CANCELLED"
	})
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.watches("band CANCELLED, fired FIRED, old CANCELLED, own ARMED")
}
