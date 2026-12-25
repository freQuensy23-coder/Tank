//go:build integration

package replay

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func (s *stage) loader(c *Case, start string) (*loader, *World) {
	s.t.Helper()
	ctx := testkit.Context(s.t)
	database, err := store.Open(ctx, store.Config{URL: s.url, MinConn: 1, MaxConn: 2, Clock: clock.System{}})
	must(s.t, err)
	s.t.Cleanup(database.Close)
	current, err := NewClock(at(s.t, start), c.cutoff, clock.System{})
	must(s.t, err)
	policy, err := sources.NewPolicy(s.gen)
	must(s.t, err)
	parser, err := sourceparse.New(sourceparse.Deps{})
	must(s.t, err)
	w := &World{Mode: FreshSession, Gen: s.gen, Store: database, ClickHouse: s.market, Clock: current}
	return newLoader(c, w, &Services{SourcePolicy: policy, SourceParser: parser}), w
}

func priced(open, known, last string) record.Record {
	row := bar(open, known)
	row["row"].(record.Record)["c"] = last
	return row
}

func TestTheRevisionThatWasKnownLastWinsWhateverItsPlaceInTheCase(t *testing.T) {
	s := newStage(t)
	open := "2020-03-01T12:00:00Z"
	l, w := s.loader(s.given(record.Record{"market": []any{
		priced(open, "2020-03-01T12:05:00Z", "3"), priced(open, "2020-03-01T12:03:00Z", "2"), priced(open, "2020-03-01T12:01:00Z", "1"),
	}}), "2020-03-01T12:01:00Z")
	must(t, l.load(t.Context()))
	last := func() string {
		found, err := w.ClickHouse.Rows(testkit.Context(t), "SELECT toString(c) AS c FROM mkt.klines_1m FINAL", nil)
		must(t, err)
		if len(found) != 1 {
			t.Fatalf("%d bars", len(found))
		}
		return record.Str(found[0], "c")
	}
	same(t, last(), "1")
	must(t, l.advance(t.Context(), at(t, "2020-03-01T12:03:00Z")))
	same(t, last(), "2")
	must(t, l.advance(t.Context(), at(t, "2020-03-01T12:05:00Z")))
	same(t, last(), "3")
}

func TestARolledBackLoadIsRepeatedInFull(t *testing.T) {
	s := newStage(t)
	l, w := s.loader(s.given(nil), "2020-03-01T12:02:00Z")
	_, err := w.Store.Exec(testkit.Context(t), `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, priority,
next_attempt_at) VALUES ('ITM-TAKEN', 'S14', 'x-i3', '2020-01-01', 'BASELINE', 1, '2020-01-01')`)
	must(t, err)
	refused(t, l.load(t.Context()), "Two replay items have the same source_id and external_id: i3")
	_, err = testkit.Admin(t, w.Store).Exec(testkit.Context(t), `DELETE FROM tank.items`)
	must(t, err)
	must(t, l.load(t.Context()))
	same(t, s.list(w, `SELECT external_id || ' ' || status FROM tank.items ORDER BY external_id`), "x-i1 NEW | x-i3 BASELINE")
	same(t, s.list(w, `SELECT kind FROM tank.supply_obs`), "UNLOCKS")
}

func TestATextThatArrivesLaterWaitsForItsMessageAndIsCheckedForARepetition(t *testing.T) {
	s := newStage(t)
	bare := func(ref string) record.Record {
		item := news(ref, "2020-03-01T12:01:00Z")
		item["source_id"] = "S01"
		delete(item, "body")
		return item
	}
	first := news("i1", "2020-03-01T12:00:30Z")
	first["source_id"] = "S01"
	whole, repeated := news("i2", "2020-03-01T12:05:00Z"), news("i4", "2020-03-01T12:05:00Z")
	whole["source_id"], repeated["source_id"], repeated["title"], repeated["body"] = "S01", "S01", first["title"], first["body"]
	message := func(at, ref string) record.Record {
		return record.Record{"at": at, "kind": "NEW_ITEM", "item": ref}
	}
	l, w := s.loader(s.given(record.Record{
		"items": []any{first, bare("i2"), bare("i4"), whole, repeated},
		"messages": []any{
			message("2020-03-01T12:01:00Z", "i1"), message("2020-03-01T12:15:00Z", "i2"), message("2020-03-01T12:16:00Z", "i4"),
		},
	}), "2020-03-01T12:01:00Z")
	must(t, l.load(t.Context()))
	must(t, l.advance(t.Context(), at(t, "2020-03-01T12:05:00Z")))
	same(t, s.list(w, `SELECT concat_ws(' ', external_id, status, to_char(next_attempt_at AT TIME ZONE 'UTC', 'HH24:MI'), body)
FROM tank.items ORDER BY external_id`), "x-i1 NEW 12:01 Body i1 | x-i2 NEW 12:15 Body i2 | x-i4 DUPLICATE 12:16 Body i1")
}

func TestAReadThatTheClockHasPassedDoesNotMoveIt(t *testing.T) {
	s := newStage(t)
	l, w := s.loader(s.given(nil), "2020-03-01T12:10:00Z")
	must(t, l.reach(t.Context(), at(t, "2020-03-01T12:05:00Z")))
	same(t, timeprec.ISO(w.Clock.Now()), "2020-03-01T12:10:00Z")
	must(t, l.reach(t.Context(), at(t, "2020-03-01T12:15:00Z")))
	same(t, timeprec.ISO(w.Clock.Now()), "2020-03-01T12:15:00Z")
	refused(t, l.reach(t.Context(), at(t, "2020-03-01T12:30:01Z")), "clock must advance monotonically within cutoff")
}

func TestAPanicWaitsForTheRunningServices(t *testing.T) {
	s := newStage(t)
	var refusals []string
	s.analyst(&refusals)
	running := &lingering{}
	report, err := Run(testkit.Context(t), s.given(nil), FreshSession, Deps{
		Gen: s.gen, DatabaseURL: s.url, ClickHouse: s.market, Deadline: 10 * time.Minute,
		Build: func(ctx context.Context, w *World) (*Services, error) {
			services, err := s.build(ctx, w)
			if err != nil {
				return nil, err
			}
			running.SessionsPort = services.Sessions
			services.Sessions, services.Timer = running, brokenTimer{}
			closing := services.Close
			services.Close = func(ctx context.Context, ids []string) error {
				running.closed = running.ended
				return closing(ctx, ids)
			}
			return services, nil
		},
	})
	must(t, err)
	same(t, []any{string(report.Status), report.Failure["error_type"]}, []any{"FAILED", "Panic"})
	if !running.closed {
		t.Fatal("the services were closed while the sessions still ran")
	}
}

type lingering struct {
	SessionsPort
	ended, closed bool
}

func (l *lingering) Run(ctx context.Context) error {
	err := l.SessionsPort.Run(ctx)
	_ = clock.System{}.Sleep(context.WithoutCancel(ctx), 100*time.Millisecond)
	l.ended = true
	return err
}

type brokenTimer struct{}

func (brokenTimer) Tick(context.Context, time.Time) error { panic("broken timer") }

func (brokenTimer) Close() {}
