//go:build integration

package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func minuteAgo(minutes int) time.Time {
	return clock.System{}.Now().Truncate(time.Minute).Add(-time.Duration(minutes) * time.Minute)
}

func (w *world) finished(event string) result {
	w.t.Helper()
	w.eventually(60*time.Second, func() bool {
		status := w.result(event).Status
		return status != "PENDING" && status != "RUNNING"
	})
	return w.result(event)
}

func TestAnOrderIsLoadedAndRecorded(t *testing.T) {
	w := newWorld(t)
	w.leads(w.start())
	anchor := minuteAgo(3)
	w.order("EVT-1", anchor, "PENDING")
	if got := w.finished("EVT-1"); got != (result{Status: "COMPLETE"}) {
		t.Fatalf("%+v", got)
	}
	if n := w.completeBars(anchor.Add(-24*time.Hour), anchor); n != 24*60 {
		t.Fatalf("%d complete minutes", n)
	}
}

func TestAnOrderLeftRunningByADeadProcessIsLoadedAgain(t *testing.T) {
	w := newWorld(t)
	w.order("EVT-1", minuteAgo(3), "RUNNING")
	w.start()
	if got := w.finished("EVT-1"); got.Status != "COMPLETE" {
		t.Fatalf("%+v", got)
	}
}

func TestAnOrderWithoutItsNotificationIsFound(t *testing.T) {
	w := newWorld(t)
	w.leads(w.start())
	if _, err := testkit.Admin(t, w.store).Exec(testkit.Context(t), "ALTER TABLE tank.capture_targets DISABLE TRIGGER USER"); err != nil {
		t.Fatal(err)
	}
	w.order("EVT-1", minuteAgo(3), "PENDING")
	if got := w.finished("EVT-1"); got.Status != "COMPLETE" {
		t.Fatalf("%+v", got)
	}
}

func TestTwoProcessesDuringARelease(t *testing.T) {
	ctx := testkit.Context(t)
	w := newWorld(t)
	w.order("EVT-1", minuteAgo(3), "PENDING")
	old := w.start()
	w.leads(old)
	w.finished("EVT-1")
	next := w.start()
	w.eventually(20*time.Second, func() bool { return w.get(next.host, "/readyz") == http.StatusOK })
	if status := w.get(next.host, "/healthz"); status != http.StatusServiceUnavailable {
		t.Fatalf("the standby says %d", status)
	}
	if a, b := w.get(old.host, "/streams"), w.get(next.host, "/streams"); a != 200 || b != 503 {
		t.Fatalf("leader %d, standby %d", a, b)
	}

	client := w.client()
	connected := func() bool {
		found, answered := client.Streams(ctx)
		return answered && len(found) > 0 && found[0].State == "CONNECTED" && found[0].TokenID == token
	}
	if !connected() {
		t.Fatal("the leader lists no connected stream")
	}
	repair := func(start, end time.Time) {
		t.Helper()
		found, err := client.Repair(ctx, token, start, end, 30*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		minutes := int(end.Sub(start) / time.Minute)
		if got := found[instrument]; got != (captureapi.Repaired{IncompleteBefore: minutes}) {
			t.Fatalf("%+v", found)
		}
		if n := w.completeBars(start, end); n != minutes {
			t.Fatalf("%d of %d minutes are readable at the answer", n, minutes)
		}
	}
	day := minuteAgo(3).Add(-24 * time.Hour)
	repair(day.Add(-60*time.Minute), day.Add(-30*time.Minute))

	fetch := func() {
		t.Helper()
		got, err := client.Fetch(ctx, captureapi.FetchRequest{Method: "GET", URL: "https://api.exchange.coinbase.com/anything", SourceID: "s"})
		if err != nil || got.Body != "hello" || got.StatusCode != 200 {
			t.Fatalf("%+v %v", got, err)
		}
	}
	fetch()
	if err := old.stop(); err != nil {
		t.Fatal(err)
	}
	fetch()
	w.leads(next)
	w.eventually(10*time.Second, connected)
	repair(day.Add(-120*time.Minute), day.Add(-90*time.Minute))
	if err := next.stop(); err != nil {
		t.Fatal(err)
	}
	if _, answered := client.Streams(ctx); answered {
		t.Fatal("nobody is left to answer")
	}
}

func TestAStandbyStopsWithoutAnError(t *testing.T) {
	w := newWorld(t)
	w.leads(w.start())
	standby := w.start()
	w.eventually(20*time.Second, func() bool { return w.get(standby.host, "/status") == http.StatusOK })
	if err := standby.stop(); err != nil {
		t.Fatal(err)
	}
}

func TestABudgetThatEndsKeepsWhatWasRead(t *testing.T) {
	w := newWorld(t)
	w.leads(w.start())
	end := minuteAgo(10)
	start := end.Add(-24 * time.Hour)
	var pages atomic.Int64
	w.exchange.slowPages(func(ctx context.Context) {
		if pages.Add(1) > 2 {
			<-ctx.Done()
		}
	})
	found, err := w.client().Repair(testkit.Context(t), token, start, end, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	got := found[instrument]
	if n := w.completeBars(start, end); got.IncompleteBefore != 24*60 || got.IncompleteAfter == 0 || n == 0 || n != 24*60-got.IncompleteAfter {
		t.Fatalf("%+v, %d minutes stored", got, n)
	}
}

func TestADatabaseWithoutTheSchemaStopsTheStart(t *testing.T) {
	w := newWorld(t)
	w.database = testkit.EmptyPostgresURL(t)
	i := w.start()
	<-i.done
	if i.err == nil {
		t.Fatal("started on a database without the schema")
	}
}

func TestAnOrderThatMovesWhileItRunsIsLoadedForItsNewAnchor(t *testing.T) {
	w := newWorld(t)
	w.leads(w.start())
	entered, release := make(chan struct{}, 64), make(chan struct{})
	w.exchange.slowPages(func(ctx context.Context) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	w.order("EVT-1", minuteAgo(5), "PENDING")
	w.eventually(20*time.Second, func() bool { return w.result("EVT-1").Status == "RUNNING" })
	<-entered
	anchor := minuteAgo(3)
	w.execute("UPDATE tank.capture_targets SET anchor = @at::timestamptz, backfill_status = 'PENDING'", pgx.NamedArgs{"at": anchor})
	close(release)
	if got := w.finished("EVT-1"); got.Status != "COMPLETE" {
		t.Fatalf("%+v", got)
	}
	if n := w.completeBars(anchor.Add(-24*time.Hour), anchor); n != 24*60 {
		t.Fatalf("%d complete minutes", n)
	}
}
