//go:build integration

package sources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func slow(id, path string) any {
	return sourceOf(id, feedOf("https://e.org"+path, "rss", "interval_s", 600))
}

func (w *world) tick() time.Duration {
	w.t.Helper()
	var polls sync.WaitGroup
	wait, err := w.s.startDue(w.ctx(), &polls)
	polls.Wait()
	must(w.t, err)
	return wait
}

func (w *world) reads(after time.Duration) int {
	w.t.Helper()
	w.clock.Advance(after)
	w.site.calls()
	w.tick()
	return len(strings.Fields(w.site.calls()))
}

func (w *world) raise(sourceID string, until time.Duration) {
	w.t.Helper()
	must(w.t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		return newsdb.RaiseFast(ctx, tx, []string{sourceID}, w.clock.Now().Add(until))
	}))
}

func TestPort_control_ticks_do_not_overpoll_failed_normal_cadence(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"))
	w.site.on("/rss", answer("<html>Broken RSS</html>"))
	for i, c := range []struct {
		after time.Duration
		reads int
	}{{0, 1}, {15 * time.Second, 0}, {584 * time.Second, 0}, {time.Second, 1}} {
		if got := w.reads(c.after); got != c.reads {
			t.Errorf("step %d: %d", i, got)
		}
	}
}

func TestPort_run_controls_wake_within_15s_for_600s_source_without_extra_reads(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"))
	w.site.on("/rss", answer(rss(release("a"))))
	if w.reads(0) != 1 || w.tick() != 15*time.Second {
		t.Error("the scheduler looks at the database every 15 seconds")
	}
	if w.reads(590*time.Second) != 0 || w.tick() != 10*time.Second {
		t.Error("the scheduler sleeps until the next read")
	}
}

func TestPort_milestone_producer_drives_source_cadence_and_cancellation(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"), slow("S06", "/other"))
	w.site.on("/rss", answer(rss(release("a"))))
	w.site.on("/other", answer(rss(release("b"))))
	w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, merged_into, stage, stage_verified, certainty, known_at, last_news_at)
		SELECT id, 'x', state, target, 'LIVE', false, 'LOW', $1, $1
		FROM (VALUES ('main', 'OPEN', NULL), ('part', 'MERGED', 'main')) AS e (id, state, target)`, testkit.Now())
	w.exec(`INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
		VALUES ('w', 'main', 'MILESTONE', 'ANALYST', 'x', 'S05', $1::timestamptz + interval '1 hour', $1::timestamptz + interval '3 hours',
			'ARMED', $1)`, testkit.Now())
	set := func(sql string) { w.exec(`UPDATE tank.watches SET ` + sql) }
	fast := func(want bool) {
		t.Helper()
		reads := 0
		if want {
			reads = 1
		}
		w.reads(10 * time.Minute)
		if early, got := w.reads(14*time.Second), w.reads(time.Second); early != 0 || got != reads {
			t.Errorf("%s: %d early reads and %d reads after 15 seconds, want %d", w.clock.Now(), early, got, reads)
		}
	}
	w.reads(0)
	fast(false)
	w.clock.Advance(45*time.Minute - w.clock.Now().Sub(testkit.Now()))
	fast(true)
	set(`status = 'FIRED', fired_at = created_at`)
	fast(true)
	set(`event_id = 'part'`)
	fast(true)
	set(`status = 'CONFIRMED'`)
	fast(false)
	set(`status = 'ARMED'`)
	fast(true)
	set(`status = 'CANCELLED'`)
	fast(false)
	set(`status = 'ARMED'`)
	w.clock.Advance(2 * time.Hour)
	fast(false)
}

func TestPort_major_assessment_producer_activates_15s_source_reads(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"))
	raised := false
	w.site.on("/rss", func(rw http.ResponseWriter, r *http.Request) {
		if !raised {
			raised = true
			w.raise("S05", 2*time.Hour)
		}
		answer(rss(release("a")))(rw, r)
	})
	if w.reads(0) != 1 || w.reads(14*time.Second) != 0 || w.reads(time.Second) != 1 {
		t.Error("the assessment made during a read starts fast reads")
	}
	w.raise("S05", time.Minute)
	if w.reads(time.Hour) != 1 || w.reads(15*time.Second) != 1 {
		t.Error("a shorter window changes nothing")
	}
	w.restart()
	if w.reads(15*time.Second) != 1 {
		t.Error("the window survives a restart")
	}
	if w.reads(time.Hour) != 1 || w.reads(15*time.Second) != 0 {
		t.Error("the window ends after two hours")
	}
}

func TestPort_due_time_uses_actual_request_start_after_budget_admission(t *testing.T) {
	limited := sourceOf("S05", feedOf("https://e.org/rss", "rss", "interval_s", 60))
	limited["limits"] = record.Record{"rate_per_min": 10}
	w := newWorld(t, limited)
	w.site.on("/rss", answer(rss(release("a"))))
	w.clock.moving = true
	w.s.limits.budgets = ratebudget.New(w.clock)
	w.tick()
	row, waited := w.feed(0), w.clock.Now().Sub(testkit.Now())
	if waited < 5*time.Second || !row.LastPollAt.Equal(w.clock.Now()) || !w.item("a").ObservedAt.Equal(w.clock.Now()) {
		t.Errorf("%s %+v", waited, row)
	}
	if w.reads(59*time.Second) != 0 || w.reads(time.Second) != 1 {
		t.Error("the interval counts from the request")
	}
}

func TestARequestedPauseSurvivesARestart(t *testing.T) {
	w := newWorld(t, sourceOf("S05", feedOf("https://e.org/rss", "rss", "interval_s", 60)))
	w.site.on("/rss", status(429, "Retry-After", "600"))
	if w.reads(0) != 1 {
		t.Error("no read")
	}
	w.raise("S05", 2*time.Hour)
	w.restart()
	if w.reads(599*time.Second) != 0 || w.reads(time.Second) != 1 {
		t.Error("the pause is not kept")
	}
	w.site.on("/rss", answer(rss(release("a"))))
	w.clock.Advance(time.Hour)
	w.tick()
	if w.feed(0).NotBefore != nil {
		t.Error("a good read ends the pause")
	}
}

func TestPort_slow_feed_does_not_block_fast_sibling_ingestion(t *testing.T) {
	w := newWorld(t, slow("S05", "/hangs"), slow("S06", "/rss"))
	open := make(chan struct{})
	w.site.on("/hangs", func(rw http.ResponseWriter, r *http.Request) {
		select {
		case <-open:
			answer(rss(release("slow")))(rw, r)
		case <-r.Context().Done():
		}
	})
	w.site.on("/rss", answer(rss(release("quick"))))
	w.during(w.s.Run, func() {
		testkit.Eventually(t, patience, func() bool { return w.items() == "quick BASELINE" })
		w.clock.Advance(time.Hour)
		testkit.Eventually(t, patience, func() bool { return len(w.feed(1).RecentReads) == 2 })
		if got := strings.Count(w.site.calls(), "/hangs"); got != 1 {
			t.Errorf("%d reads of one feed at the same time", got)
		}
		close(open)
		testkit.Eventually(t, patience, func() bool { return w.items() == "quick BASELINE | slow BASELINE" })
	})
}

func TestTheReaderStopsWhenTheLockOfTheServiceIsLost(t *testing.T) {
	w := newWorld(t, slow("S05", "/hangs"))
	started := make(chan struct{})
	w.site.on("/hangs", func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	done := make(chan error, 1)
	go func() { done <- w.s.Run(w.ctx()) }()
	<-started
	close(w.lost)
	if err := <-done; err == nil {
		t.Error("no error")
	}
	if got := w.feed(0).RecentReads; len(got) != 0 {
		t.Error(got)
	}
}

func TestAFeedAddedToTheConfigurationStartsWithABaseline(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"))
	w.site.on("/rss", answer(rss(release("a"))))
	w.reads(0)
	w.gen = sourcesOnly(t, w.env.Gen, []any{slow("S05", "/new")})
	w.restart()
	w.site.on("/new", answer(rss(release("b"))))
	w.reads(0)
	same(t, w.items(), "a BASELINE | b BASELINE")
	same(t, w.list(`SELECT feed FROM tank.feeds ORDER BY feed`, nil), "https://e.org/new | https://e.org/rss")
	if found, err := w.s.Health(w.ctx()); err != nil || len(found) != 1 {
		t.Error(found, err)
	}
}

type addresses []string

func (a addresses) LookupHost(context.Context, string) ([]string, error) { return a, nil }

func TestTheOtherTankCaptureIsAskedWhenOneIsNotReady(t *testing.T) {
	w := newWorld(t, sourceOf("S10", feedOf("https://www.okx.com/api/a", "json")))
	w.known()
	var asked []string
	transport := testkit.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Hostname())
		reply, code := any(captureapi.Failure{Reason: captureapi.ReasonNotLeader}), http.StatusServiceUnavailable
		if r.URL.Hostname() == "10.0.0.2" {
			reply, code = captureapi.FetchResponse{
				StatusCode: http.StatusOK, FetchedAt: testkit.Now(),
				BodyB64: []byte(`{"code":"0","data":[{"details":[{"title":"Listing","url":"https://e.org/1","pTime":"1792238400000"}]}]}`),
			}, http.StatusOK
		}
		written, err := json.Marshal(reply)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: bodyOf(written), Request: r}, nil
	})
	client, err := captureclient.New(captureclient.Deps{Resolver: addresses{"10.0.0.1", "10.0.0.2"}, Transport: transport})
	must(t, err)
	w.s.Capture = client
	w.poll("S10", 0)
	same(t, strings.Join(asked, " "), "10.0.0.1 10.0.0.2")
	same(t, w.items(), "https://e.org/1|1792238400000 NEW")
}

func TestAPublisherThatNeverAnswers(t *testing.T) {
	w := newWorld(t, official())
	w.known()
	w.s.http.Transport = testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, os.ErrDeadlineExceeded })
	w.poll("S05", 0)
	if row := w.feed(0); len(row.RecentReads) != 1 || row.RecentReads[0] || row.LastError == nil {
		t.Errorf("%+v", row)
	}
	same(t, w.clock.sleeps(), "2s 4s 8s")
}

func TestARowOfAFeedThatDisappearsStopsOnlyThatRead(t *testing.T) {
	w := newWorld(t, official())
	_, err := testkit.Admin(t, w.env.Store).Exec(w.ctx(), `TRUNCATE tank.feeds`)
	must(t, err)
	w.poll("S05", 0)
	if lines := w.logs.take("cannot load the state of a feed"); len(lines) != 1 {
		t.Error(lines)
	}
	if err := newsdb.StartPoll(w.ctx(), w.env.Store, "S05", "https://e.org/rss", testkit.Now()); err == nil || errors.Is(err, pgx.ErrNoRows) {
		t.Error(err)
	}
}

func TestAClockThatWasAheadDoesNotSilenceAFeed(t *testing.T) {
	w := newWorld(t, slow("S05", "/rss"))
	w.site.on("/rss", answer(rss(release("a"))))
	if w.reads(0) != 1 || w.reads(30*24*time.Hour) != 1 {
		t.Error("no read")
	}
	for name, restart := range map[string]func(){"running": func() {}, "restarted": w.restart} {
		restart()
		if w.reads(-10*24*time.Hour) != 1 || w.reads(599*time.Second) != 0 || w.reads(time.Second) != 1 {
			t.Errorf("%s: the feed waits for the wrong time", name)
		}
	}
}
