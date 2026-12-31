//go:build integration

package timer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const day = 24 * time.Hour

var errRefused = errors.New("the session refused the message")

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type sessions struct {
	contracts.Sessions
	env   *testkit.Env
	after func(ctx context.Context, tx store.Tx) error

	mu      sync.Mutex
	refused string
}

func (s *sessions) refuse(eventID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused = eventID
}

func (s *sessions) Post(ctx context.Context, tx store.Tx, in contracts.Input) (contracts.Posted, error) {
	s.mu.Lock()
	refused := s.refused == in.To.EventID
	s.mu.Unlock()
	if refused {
		return contracts.Posted{}, errRefused
	}
	open, err := agentdb.OpenFor(ctx, tx, in.To.EventID)
	if err != nil {
		return contracts.Posted{}, err
	}
	now := s.env.Clock.Now()
	if open == nil {
		open = &rows.Session{
			SessionID: s.env.IDs.NewID("SES"), EventID: in.To.EventID, Status: rows.SessionOpen, OpenedAt: now,
			LastInputAt: now, Model: "m", PromptVersion: "p",
		}
		if err := agentdb.AddSession(ctx, tx, *open); err != nil {
			return contracts.Posted{}, err
		}
	}
	if _, err := agentdb.LockSessions(ctx, tx, open.SessionID); err != nil {
		return contracts.Posted{}, err
	}
	content, err := json.Marshal(rows.InputContent{Payload: in.Payload})
	if err != nil {
		return contracts.Posted{}, err
	}
	added, err := agentdb.AddInput(ctx, tx, rows.Message{
		SessionID: open.SessionID, DedupKey: &in.Key, Priority: in.Priority, Content: content, CreatedAt: now,
	})
	if err == nil && s.after != nil {
		err = s.after(ctx, tx)
	}
	return contracts.Posted{SessionID: open.SessionID, Duplicate: !added}, err
}

type fixture struct {
	*testing.T
	*journal
	env      *testkit.Env
	sessions *sessions
	market   market
	timer    *Timer
}

type market struct {
	percent float64
	unknown bool
	fail    error
	asked   []string
}

func (m *market) Since(_ context.Context, token string, since, now time.Time) (float64, bool, error) {
	m.asked = append(m.asked, token+" "+since.Format("15:04")+" "+now.Format("15:04"))
	failed := m.fail
	m.fail = nil
	return m.percent, !m.unknown, failed
}

func newFixture(t *testing.T, steps ...workloop.Step) *fixture {
	t.Helper()
	env := testkit.NewEnv(t)
	env.Clock.Set(noon)
	f := &fixture{T: t, journal: &journal{}, env: env, sessions: &sessions{env: env}}
	f.restart(steps...)
	return f
}

func (f *fixture) restart(steps ...workloop.Step) {
	f.Helper()
	timer, err := New(Deps{
		Store: f.env.Store, Gen: f.env.Gen, Clock: f.env.Clock, Sessions: f.sessions, Moves: &f.market, Steps: steps,
		Log: slog.New(slog.NewTextHandler(f.journal, nil)),
	})
	must(f, err)
	f.timer = timer
}

func (f *fixture) tick(at time.Time) error {
	f.Helper()
	f.env.Clock.Set(at)
	return f.timer.Tick(testkit.Context(f), at)
}

func (f *fixture) ok(at time.Time) {
	f.Helper()
	must(f, f.tick(at))
}

func (f *fixture) exec(sql string, args ...any) {
	f.Helper()
	_, err := f.env.Store.Exec(testkit.Context(f), sql, args...)
	must(f, err)
}

func (f *fixture) text(sql string) string {
	f.Helper()
	found, _, err := store.One[string](testkit.Context(f), f.env.Store, sql, nil)
	must(f, err)
	return found
}

func (f *fixture) read(want, sql string) {
	f.Helper()
	if got := f.text(sql); got != want {
		f.Fatalf("got %q, want %q", got, want)
	}
}

func (f *fixture) event(id string, at time.Time) {
	f.Helper()
	must(f, f.env.Store.InTx(testkit.Context(f), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Create(ctx, tx, rows.Event{
			EventID: id, Statement: "statement of " + id, TokenIDs: []string{"T"}, Lifecycle: rows.LifecycleOpen,
			KnownAt: at, LastNewsAt: at,
		})
	}))
}

func (f *fixture) milestone(id, eventID string, due time.Time) {
	f.Helper()
	source := "S14"
	must(f, f.env.Store.InTx(testkit.Context(f), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddMilestone(ctx, tx, rows.Milestone{
			MilestoneID: id, EventID: eventID, Text: "name of " + id, SourceID: &source, DueAt: due,
			Status: rows.MilestoneArmed, CreatedAt: due.Add(-day),
		})
	}))
}

func (f *fixture) milestones(want string) {
	f.Helper()
	f.read(want, `SELECT coalesce(string_agg(milestone_id || ' ' || status, ', ' ORDER BY milestone_id), '') FROM tank.milestones`)
}

func (f *fixture) events(want string) {
	f.Helper()
	f.read(want, `SELECT string_agg(event_id || ' ' || lifecycle, ', ' ORDER BY event_id) FROM tank.events`)
}

type sent struct {
	EventID, Key string
	Priority     int16
	Payload      json.RawMessage
}

func (f *fixture) sent() []sent {
	f.Helper()
	found, err := store.Collect[sent](testkit.Context(f), f.env.Store, `SELECT s.event_id, m.dedup_key AS key, m.priority,
	m.content->'payload' AS payload FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
WHERE m.kind = 'INPUT' ORDER BY m.id`, nil)
	must(f, err)
	return found
}

func (f *fixture) keys() []string {
	f.Helper()
	keys := []string{}
	for _, message := range f.sent() {
		keys = append(keys, message.Key)
	}
	return keys
}

func (f *fixture) messages(want ...string) {
	f.Helper()
	if got := f.keys(); !slices.Equal(got, append([]string{}, want...)) {
		f.Fatalf("messages %q, want %q", got, want)
	}
}

func (f *fixture) waitForLock() {
	f.Helper()
	admin := testkit.Admin(f, f.env.Store)
	testkit.Eventually(f, time.Minute, func() bool {
		var waiting bool
		err := admin.QueryRow(testkit.Context(f), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		must(f, err)
		return waiting
	})
}

func TestADayOfFakeTime(t *testing.T) {
	var closing []time.Time
	f := newFixture(t, workloop.Step{Name: "sessions", Every: 5 * time.Minute, Run: func(_ context.Context, now time.Time) error {
		closing = append(closing, now)
		return nil
	}})
	start := noon.Add(-12 * time.Hour)
	f.env.Clock.Set(start)
	f.event("busy", start)
	f.event("quiet", start.Add(-7*day+9*time.Hour))
	f.milestone("stone", "busy", start.Add(6*time.Hour+30*time.Second))
	f.exec(`INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload) VALUES ('T', 'UNLOCKS', '', $1, '{}')`, start.Add(-8*day))
	appeared := map[string]string{}
	for minute := range 24 * 60 {
		at := start.Add(time.Duration(minute) * time.Minute)
		f.ok(at)
		for _, key := range f.keys() {
			if _, known := appeared[key]; !known {
				appeared[key] = at.Format("15:04")
			}
		}
		for name, sql := range map[string]string{
			"closed":  `SELECT CASE WHEN lifecycle = 'CLOSED' THEN 'x' ELSE '' END FROM tank.events WHERE event_id = 'quiet'`,
			"deleted": `SELECT CASE WHEN count(*) = 0 THEN 'x' ELSE '' END FROM tank.supply_obs`,
		} {
			if _, known := appeared[name]; !known && f.text(sql) != "" {
				appeared[name] = at.Format("15:04")
			}
		}
	}
	want := map[string]string{"deleted": "02:00", "milestone:stone": "06:01", "closed": "09:00"}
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
	f.milestones("stone FIRED")
	f.events("busy OPEN, quiet CLOSED")
}

func TestAMilestoneFiresOnceAlsoAfterARestart(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon.Add(-day))
	f.milestone("m", "e", noon.Add(time.Minute))
	f.milestone("dropped", "e", noon.Add(time.Minute))
	f.exec(`UPDATE tank.milestones SET status = 'CANCELLED' WHERE milestone_id = 'dropped'`)
	f.ok(noon)
	f.messages()
	f.restart()
	f.ok(noon.Add(time.Minute))
	f.ok(noon.Add(2 * time.Minute))
	f.restart()
	f.ok(noon.Add(3 * time.Hour))
	f.milestones("dropped CANCELLED, m FIRED")
	f.messages("milestone:m")
	message := f.sent()[0]
	var payload rows.MilestonePayload
	must(t, json.Unmarshal(message.Payload, &payload))
	want := rows.MilestonePayload{
		Kind: "MILESTONE", EventID: "e", MilestoneID: "m", Text: "name of m", DueAt: "2026-10-18T12:01:00Z", SourceID: "S14",
	}
	if payload != want || message.Priority != rows.NewsPriority {
		t.Fatalf("%+v", message)
	}
	f.read("2026-10-18 12:01:00 2026-10-18 12:01:00", `SELECT concat_ws(' ', to_char(m.fired_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS'),
	to_char(e.last_news_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')) FROM tank.milestones m JOIN tank.events e USING (event_id)
WHERE m.milestone_id = 'm'`)
}

func TestAMilestoneOfAMergedStoryReportsToTheSurvivor(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"absorbed", "survivor"} {
		f.event(id, noon)
	}
	f.milestone("m", "absorbed", noon)
	merging, release, merged := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testkit.Context(t)
	go func() {
		merged <- f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			err := eventsdb.Merge(ctx, tx, "survivor", "absorbed")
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
	must(t, <-merged)
	must(t, <-ticked)
	f.messages("milestone:m")
	if got := f.sent()[0]; got.EventID != "survivor" || !strings.Contains(string(got.Payload), `"event_id":"survivor"`) {
		t.Fatalf("%+v", got)
	}
}

func TestOneFailingStoryDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		f.event(id, noon)
		f.milestone("m-"+id, id, noon)
	}
	f.sessions.refuse("a")
	if err := f.tick(noon); !errors.Is(err, errRefused) {
		t.Fatal(err)
	}
	f.messages("milestone:m-b", "milestone:m-c")
	f.milestones("m-a ARMED, m-b FIRED, m-c FIRED")
	if !strings.Contains(f.log(), "milestones maintenance failed; next tick will retry") {
		t.Fatal(f.log())
	}
	f.sessions.refuse("")
	f.ok(noon.Add(time.Minute))
	f.messages("milestone:m-b", "milestone:m-c", "milestone:m-a")
}

func TestAMilestoneAndItsMessageAreSettledTogether(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon)
	f.milestone("m", "e", noon)
	lost := errors.New("lost after the message was added")
	f.sessions.after = func(context.Context, store.Tx) error { return lost }
	if err := f.tick(noon); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	f.messages()
	f.milestones("m ARMED")
	f.sessions.after = nil
	f.ok(noon.Add(time.Minute))
	f.messages("milestone:m")
	f.milestones("m FIRED")
}

func TestTwoTimersSendEveryMessageOnce(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon)
	f.milestone("m", "e", noon)
	first := f.timer
	f.restart()
	results := make(chan error, 2)
	ctx := testkit.Context(t)
	for _, timer := range []*Timer{first, f.timer} {
		go func() { results <- timer.Tick(ctx, noon) }()
	}
	must(t, errors.Join(<-results, <-results))
	f.messages("milestone:m")
}

func TestALockedStoryDoesNotKeepTheDatesOfOthersFromTheirMinute(t *testing.T) {
	f := newFixture(t)
	u := &upkeep{store: f.env.Store, sessions: f.sessions, log: slog.New(slog.NewTextHandler(f.journal, nil)), settling: time.Second}
	for _, id := range []string{"held", "z-free"} {
		f.event(id, noon.Add(-8*day))
		f.milestone("m-"+id, id, noon)
	}
	must(t, f.env.Store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "held"); err != nil {
			return err
		}
		limited, cancel := context.WithTimeout(testkit.Context(t), 30*time.Second)
		defer cancel()
		if err := u.milestones(limited, noon); err == nil {
			t.Error("rows that could not be settled are not reported")
		}
		return nil
	}))
	f.milestones("m-held ARMED, m-z-free FIRED")
	f.messages("milestone:m-z-free")
	must(t, u.milestones(testkit.Context(t), noon.Add(time.Minute)))
	f.milestones("m-held FIRED, m-z-free FIRED")
}

func TestAStoryClosesSevenDaysAfterItsLastNews(t *testing.T) {
	f := newFixture(t)
	f.event("late", noon.Add(-7*day+time.Minute))
	f.event("old", noon.Add(-7*day))
	f.ok(noon)
	f.events("late OPEN, old CLOSED")
	f.ok(noon.Add(time.Minute))
	f.events("late CLOSED, old CLOSED")
}

func TestAStoryWithAnArmedDateStaysOpen(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"armed", "cancelled", "merged"} {
		f.event(id, noon.Add(-9*day))
		f.milestone("m-"+id, id, noon.Add(day))
	}
	f.exec(`UPDATE tank.milestones SET status = 'CANCELLED' WHERE milestone_id <> 'm-armed'`)
	f.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'armed' WHERE event_id = 'merged'`)
	f.ok(noon)
	f.events("armed OPEN, cancelled CLOSED, merged MERGED")
	f.ok(noon.Add(day))
	f.events("armed OPEN, cancelled CLOSED, merged MERGED")
	f.ok(noon.Add(8*day - time.Minute))
	f.events("armed OPEN, cancelled CLOSED, merged MERGED")
	f.ok(noon.Add(8 * day))
	f.events("armed CLOSED, cancelled CLOSED, merged MERGED")
}

func TestClosingChecksTheStoryAgainUnderItsLock(t *testing.T) {
	f := newFixture(t)
	f.event("e", noon.Add(-8*day))
	changing, release, changed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testkit.Context(t)
	go func() {
		changed <- f.env.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			err := eventsdb.FreshNews(ctx, tx, "e", noon)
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
	must(t, <-changed)
	must(t, <-ticked)
	f.events("e OPEN")
}
