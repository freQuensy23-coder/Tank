//go:build integration

package agentdb_test

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestASessionIsWrittenAndReadBack(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvent(t, s, "E1", "E2")
	first := openSession("S1", "")
	first.SheetRevisions = map[string]int32{"uniswap:UNI": 2}
	addSession(t, s, first, openSession("S2", "E2"))

	got, err := agentdb.Session(ctx, s, "S1")
	must(t, err)
	if !reflect.DeepEqual(*got, first) {
		t.Fatalf("got  %+v\nwant %+v", *got, first)
	}
	if missing, err := agentdb.Session(ctx, s, "nope"); err != nil || missing != nil {
		t.Fatalf("%v %v", missing, err)
	}
	if none, err := agentdb.OpenFor(ctx, s, "E1"); err != nil || none != nil {
		t.Fatalf("%v %v", none, err)
	}
	second, err := agentdb.OpenFor(ctx, s, "E2")
	must(t, err)
	equal(t, second.SessionID, "S2")
	equal(t, len(second.SheetRevisions), 0)
	equal(t, text(t, s, "SELECT sheet_revisions::text FROM tank.agent_sessions WHERE session_id = 'S2'"), "{}")

	changed := first
	changed.EventID, changed.Status, changed.StatusReason = ptr("E1"), rows.SessionFailed, ptr("Gateway\x00Error")
	changed.LastInputAt, changed.ClosedAt = now.Add(time.Hour), ptr(now.Add(2*time.Hour))
	changed.TurnStartedAt, changed.TurnAttempts, changed.NextTurnAt = ptr(now.Add(time.Minute)), 1, ptr(now.Add(2*time.Minute))
	changed.RemindersSent, changed.SandboxSpec, changed.Model, changed.PromptVersion = 3, ptr("spec"), "m2", "p2"
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return agentdb.SaveSession(ctx, tx, changed) })
	changed.StatusReason = ptr("GatewayError")
	got, err = agentdb.Session(ctx, s, "S1")
	must(t, err)
	if !reflect.DeepEqual(*got, changed) {
		t.Fatalf("got  %+v\nwant %+v", *got, changed)
	}
	if none, err := agentdb.OpenFor(ctx, s, "E1"); err != nil || none != nil {
		t.Fatalf("a failed session counts as open: %v %v", none, err)
	}
	refused(t, s, string(fault.RuntimeError), "nope", func(ctx context.Context, tx store.Tx) error {
		return agentdb.SaveSession(ctx, tx, openSession("nope", ""))
	})
}

func TestTheDatabaseRefusesWrongSessions(t *testing.T) {
	s := testkit.Postgres(t)
	addEvent(t, s, "E1")
	addSession(t, s, openSession("S1", "E1"))
	add := func(session rows.Session) func(context.Context, store.Tx) error {
		return func(ctx context.Context, tx store.Tx) error { return agentdb.AddSession(ctx, tx, session) }
	}
	save := func(session rows.Session) func(context.Context, store.Tx) error {
		return func(ctx context.Context, tx store.Tx) error { return agentdb.SaveSession(ctx, tx, session) }
	}
	refused(t, s, "UniqueViolation", "agent_sessions_one_open_idx", add(openSession("S2", "E1")))
	refused(t, s, "UniqueViolation", "agent_sessions_pkey", add(openSession("S1", "")))
	refused(t, s, "ForeignKeyViolation", "agent_sessions_event_id_fkey", add(openSession("S2", "nope")))
	closed := openSession("S1", "E1")
	closed.Status = rows.SessionClosed
	refused(t, s, "CheckViolation", "agent_sessions_closed_check", save(closed))
	closed.Status, closed.ClosedAt = "IDLE", &now
	refused(t, s, "CheckViolation", "agent_sessions_status_check", save(closed))

	failed := openSession("S1", "E1")
	failed.Status, failed.ClosedAt = rows.SessionFailed, &now
	inTx(t, s, save(failed))
	addSession(t, s, openSession("S2", "E1"))
	refused(t, s, "UniqueViolation", "agent_sessions_one_open_idx", save(openSession("S1", "E1")))
}

func TestTwoProducersOpenOneSession(t *testing.T) {
	s := testkit.Postgres(t)
	addEvent(t, s, "E1")
	errs := make([]error, 2)
	var group sync.WaitGroup
	for i, id := range []string{"S1", "S2"} {
		group.Go(func() {
			errs[i] = s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				return agentdb.AddSession(ctx, tx, openSession(id, "E1"))
			})
		})
	}
	group.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("%v", errs)
	}
	equal(t, text(t, s, "SELECT count(*)::text FROM tank.agent_sessions"), "1")
}

func TestLockedSessionsBlockWritersButNotNewMessages(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	done := make(chan error, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		locked, err := agentdb.LockSessions(ctx, tx, "S2", "S1", "S1", "nope")
		must(t, err)
		equal(t, len(locked), 2)
		addInput(t, s, input("S1", "telegram:1", 0, 0))
		go func() {
			done <- s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				again, err := agentdb.LockSessions(ctx, tx, "S1")
				if err == nil && again["S1"].RemindersSent != 4 {
					t.Errorf("the second writer saw the old row: %+v", again["S1"])
				}
				return err
			})
		}()
		waitForLock(t, s)
		session := locked["S1"]
		session.RemindersSent = 4
		return agentdb.SaveSession(ctx, tx, session)
	})
	must(t, <-done)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		locked, err := agentdb.LockSessions(ctx, tx)
		equal(t, len(locked), 0)
		return err
	})
}

func TestCrossingSessionLocksDoNotDeadlock(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	var group sync.WaitGroup
	for i := range 20 {
		ids := []string{"S1", "S2"}
		if i%2 == 1 {
			ids = []string{"S2", "S1"}
		}
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				locked, err := agentdb.LockSessions(ctx, tx, ids...)
				if err != nil {
					return err
				}
				for _, id := range ids {
					session := locked[id]
					session.RemindersSent++
					if err := agentdb.SaveSession(ctx, tx, session); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, text(t, s, "SELECT string_agg(reminders_sent::text, ' ') FROM tank.agent_sessions"), "20 20")
}

func TestRunnableSessionsInOrder(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	runnable := func(at time.Time, busy []string, n int) string {
		t.Helper()
		found, err := agentdb.Runnable(ctx, s, at, busy, n)
		must(t, err)
		return strings.Join(found, " ")
	}
	equal(t, runnable(now, nil, 5), "")
	cut, cutEarlier, paused := openSession("cut", ""), openSession("cut-earlier", ""), openSession("paused", "")
	cut.TurnStartedAt, cutEarlier.TurnStartedAt, paused.TurnStartedAt = &now, ptr(now.Add(-time.Minute)), ptr(now.Add(-time.Hour))
	paused.TurnAttempts, paused.NextTurnAt = 1, ptr(now.Add(time.Minute))
	failed, closed := openSession("failed", ""), openSession("closed", "")
	failed.Status, failed.ClosedAt, failed.TurnStartedAt = rows.SessionFailed, &now, &now
	closed.Status, closed.ClosedAt = rows.SessionClosed, &now
	addSession(t, s, cut, cutEarlier, paused, failed, closed, openSession("idle", ""),
		openSession("older", ""), openSession("newer", ""), openSession("question", ""), openSession("deferred", ""))
	addInput(t, s, input("deferred", "item:D", 2, time.Hour), input("older", "item:A", 1, 0), input("newer", "item:B", 1, time.Hour),
		input("newer", "item:C", 2, 0), input("question", "item:Q", 2, 0), input("question", "telegram:1", 0, 0),
		input("failed", "telegram:2", 0, 0), input("closed", "telegram:3", 0, 0), input("cut", "telegram:4", 0, 0))

	equal(t, runnable(now, nil, 20), "cut-earlier cut question older newer deferred")
	equal(t, runnable(now, []string{}, 3), "cut-earlier cut question")
	equal(t, runnable(now, []string{"cut", "question"}, 2), "cut-earlier older")
	equal(t, runnable(now.Add(time.Minute), nil, 1), "paused")
	equal(t, runnable(now, nil, 0), "")
	equal(t, runnable(now, nil, -1), "")
}

func TestStallFacts(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	since := now.Add(-15 * time.Minute)
	stall := func() agentdb.StallFacts {
		t.Helper()
		facts, err := agentdb.Stall(ctx, s, since)
		must(t, err)
		return facts
	}
	if facts := stall(); !reflect.DeepEqual(facts, agentdb.StallFacts{}) {
		t.Fatalf("%+v", facts)
	}
	failed := openSession("failed", "")
	failed.Status, failed.ClosedAt = rows.SessionFailed, &now
	running := openSession("running", "")
	running.TurnStartedAt = ptr(now.Add(-20 * time.Minute))
	addSession(t, s, openSession("S1", ""), failed, running)
	addInput(t, s, input("S1", "item:A", 1, time.Minute), input("S1", "item:B", 1, time.Hour),
		input("failed", "telegram:1", 0, 3*time.Hour), input("running", "item:C", 1, 2*time.Hour))
	facts := stall()
	if facts.Waiting != 2 || !facts.OldestWaiting.Equal(now.Add(-time.Hour)) || facts.Running != 1 ||
		!facts.RunningSince.Equal(now.Add(-20*time.Minute)) || facts.ModelCallsWithin != 0 {
		t.Fatalf("%+v", facts)
	}
	appendMessage(t, s, assistant("running", since.Add(-time.Second)))
	appendMessage(t, s, result("running", "c", "bash", rows.ToolOK, `{}`, now))
	equal(t, stall().ModelCallsWithin, 0)
	appendMessage(t, s, assistant("running", since))
	summary := assistant("running", now)
	summary.Kind, summary.ReplacesTo = rows.MessageSummary, ptr(int32(1))
	appendMessage(t, s, summary)
	equal(t, stall().ModelCallsWithin, 2)
}
