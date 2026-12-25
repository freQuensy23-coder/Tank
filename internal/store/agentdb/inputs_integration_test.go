//go:build integration

package agentdb_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	itemStates = "SELECT string_agg(item_id || ' ' || session_id || ' ' || status, ', ' ORDER BY item_id) FROM tank.items"
	awkward    = `{"b": "a\u0000b \ud800 <&>" , "a":1.10,"a2":12345678901234567890.0,"payload":{}}`
)

func move(t *testing.T, s *store.Store, from, to string, why agentdb.MoveReason) []rows.Message {
	t.Helper()
	var moved []rows.Message
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		moved, err = agentdb.MoveWaiting(ctx, tx, from, to, why)
		return err
	})
	return moved
}

func movingCase(t *testing.T) *store.Store {
	t.Helper()
	s := testkit.Postgres(t)
	addEvent(t, s, "E1", "E2")
	addSession(t, s, openSession("S1", "E1"), openSession("S2", "E2"))
	addItem(t, s, "S2", "I1", "I2", "I3")
	addInput(t, s, input("S1", contracts.KeyItem("I1", 0), 1, 0), input("S1", contracts.KeyItem("I1", 1), 1, 0),
		input("S2", contracts.KeyItem("I3", 0), 1, 0))
	takeKey(t, s, "S1", "item:I1")
	takeKey(t, s, "S1", "item:I1:1")
	takeKey(t, s, "S2", "item:I3")
	addInput(t, s, input("S2", "item:I2", 50, 2*time.Minute), input("S2", "item:I1", 50, time.Minute),
		input("S2", contracts.KeyReminder(1), 50, 0), input("S2", contracts.KeyQuestion(77), 10, 0))
	return s
}

func TestAnInputEntersASessionOnce(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	var added atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				ok, err := agentdb.AddInput(ctx, tx, input("S1", "item:A", 2, time.Minute))
				if ok {
					added.Add(1)
				}
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, added.Load(), 1)
	taken := takeKey(t, s, "S1", "item:A")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		again, err := agentdb.AddInput(ctx, tx, input("S1", "item:A", 2, 0))
		equal(t, again, false)
		return err
	})
	equal(t, *taken.Seq, 1)
	addInput(t, s, input("S2", "item:A", 1, 0))
}

func TestWaitingInputsComeByPriorityThenAge(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	addInput(t, s, input("S1", "item:deferred", 2, time.Hour), input("S1", "item:first", 1, 0), input("S1", "item:second", 1, time.Hour),
		input("S1", "telegram:1", 0, 0), input("S2", "telegram:2", 0, 0))
	equal(t, keys(waiting(t, s, "S1")), "telegram:1 item:first item:second item:deferred")
	takeKey(t, s, "S1", "item:first")
	equal(t, keys(waiting(t, s, "S1")), "telegram:1 item:second item:deferred")
	equal(t, len(waiting(t, s, "nope")), 0)
}

func TestATakenInputHoldsTheTextAndKeepsItsKeyAndAge(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""))
	equal(t, appendMessage(t, s, assistant("S1", now)), 1)
	addInput(t, s, input("S1", "item:A", 50, 2*time.Minute))
	before := waiting(t, s, "S1")[0]
	content := json.RawMessage(`{"payload":{"n":2},"text":"what the model \u0000 reads"}`)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		taken, err := agentdb.Take(ctx, tx, before.ID, content)
		must(t, err)
		if *taken.Seq != 2 || *taken.DedupKey != "item:A" || taken.Priority != 50 || !taken.CreatedAt.Equal(before.CreatedAt) ||
			taken.Kind != rows.MessageInput || taken.SessionID != "S1" || string(taken.Content) != string(content) || taken.ID == before.ID {
			t.Fatalf("%+v", taken)
		}
		for _, id := range []int64{before.ID, taken.ID} {
			again, err := agentdb.Take(ctx, tx, id, content)
			must(t, err)
			if again != nil {
				t.Fatalf("taken twice: %+v", again)
			}
		}
		return nil
	})
	equal(t, text(t, s, "SELECT count(*)::text FROM tank.agent_messages"), "2")
}

func TestTwoTakersGetOneInput(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""))
	addInput(t, s, input("S1", "item:A", 1, 0))
	id := waiting(t, s, "S1")[0].ID
	var got atomic.Int32
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				taken, err := agentdb.Take(ctx, tx, id, json.RawMessage(`{}`))
				if taken != nil {
					got.Add(1)
				}
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, got.Load(), 1)
	equal(t, text(t, s, "SELECT string_agg(dedup_key || ' ' || seq, ',') FROM tank.agent_messages"), "item:A 1")
}

func TestAMergeMovesNewsAndLeavesQuestionsAndReminders(t *testing.T) {
	s := movingCase(t)
	addInput(t, s, input("S2", contracts.KeyResearch("E2"), contracts.ResearchPriority, 0),
		input("S2", contracts.KeyScheduleWake("W", now), contracts.WakePriority, 0),
		input("S1", contracts.KeyResearch("E1"), contracts.ResearchPriority, 0))
	moved := move(t, s, "S2", "S1", agentdb.MoveMerge)
	equal(t, keys(moved), "item:I2 item:I1:2")
	if m := moved[1]; m.SessionID != "S1" || m.Priority != 50 || !m.CreatedAt.Equal(now.Add(-time.Minute)) || m.Seq != nil ||
		string(m.Content) != `{"payload":{"key":"item:I1"}}` {
		t.Fatalf("%+v", m)
	}
	equal(t, keys(waiting(t, s, "S1")), "research:E1 item:I2 item:I1:2")
	equal(t, keys(waiting(t, s, "S2")), "telegram:77 reminder:1")
	equal(t, text(t, s, itemStates), "I1 S1 WITH_AGENT, I2 S1 WITH_AGENT, I3 S2 WITH_AGENT")
	addInput(t, s, input("S1", contracts.KeyReminder(1), 1, 0), input("S1", contracts.KeyMerge("E2"), 1, 0))
	equal(t, len(move(t, s, "S2", "S1", agentdb.MoveMerge)), 0)
}

func TestAFailedSessionHandsOverEverythingButReminders(t *testing.T) {
	s := movingCase(t)
	failed := openSession("S2", "E2")
	failed.Status, failed.StatusReason, failed.ClosedAt = rows.SessionFailed, ptr("x"), &now
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		must(t, agentdb.SaveSession(ctx, tx, failed))
		must(t, agentdb.AddSession(ctx, tx, openSession("S3", "E2")))
		moved, err := agentdb.MoveWaiting(ctx, tx, "S2", "S3", agentdb.MoveFailure)
		equal(t, keys(moved), "item:I2 item:I1 telegram:77")
		return err
	})
	equal(t, len(waiting(t, s, "S2")), 0)
	equal(t, keys(waiting(t, s, "S3")), "telegram:77 item:I2 item:I1")
	equal(t, text(t, s, itemStates), "I1 S3 WITH_AGENT, I2 S3 WITH_AGENT, I3 S2 WITH_AGENT")

	failed = openSession("S3", "E2")
	failed.Status, failed.ClosedAt = rows.SessionFailed, &now
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		must(t, agentdb.SaveSession(ctx, tx, failed))
		return agentdb.AddSession(ctx, tx, openSession("S4", "E2"))
	})
	equal(t, keys(move(t, s, "S3", "S4", agentdb.MoveFailure)), "item:I2 item:I1 telegram:77")
}

func TestAnInputKnownToTheTargetIsNotDoubled(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	addItem(t, s, "S2", "I1", "I10")
	addInput(t, s, input("S1", "watch:W", 1, 0), input("S2", "watch:W", 1, 0), input("S2", "watch:W:missed", 1, 0),
		input("S1", "item:I1", 1, 0), input("S1", "item:I10", 1, 0), input("S1", "item:I10:4", 1, 0), input("S2", "item:I1", 1, 0))
	equal(t, keys(move(t, s, "S2", "S1", agentdb.MoveMerge)), "watch:W:missed item:I1:1")
	equal(t, text(t, s, itemStates), "I1 S1 WITH_AGENT, I10 S2 WITH_AGENT")
}

func TestDroppedInputsAreReturned(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""))
	addInput(t, s, input("S1", "item:read", 1, 0), input("S1", "item:A", 1, 0), input("S1", "telegram:7", 0, 0), input("S1", "reminder:1", 1, 0))
	takeKey(t, s, "S1", "item:read")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		dropped, err := agentdb.DropWaiting(ctx, tx, "S1")
		equal(t, keys(dropped), "item:A telegram:7 reminder:1")
		return err
	})
	equal(t, text(t, s, "SELECT string_agg(dedup_key, ',') FROM tank.agent_messages"), "item:read")
}

func TestARowWithNULIsWrittenReadTakenAndMovedUnchanged(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	addItem(t, s, "S1", "A")
	m := input("S1", "item:A", 1, 0)
	m.Content = json.RawMessage(awkward)
	addInput(t, s, m)
	equal(t, string(waiting(t, s, "S1")[0].Content), awkward)
	equal(t, string(move(t, s, "S1", "S2", agentdb.MoveMerge)[0].Content), awkward)
	equal(t, string(takeKey(t, s, "S2", "item:A").Content), awkward)
	appendMessage(t, s, result("S2", "c1", "bash", rows.ToolError, awkward, now))
	equal(t, text(t, s, "SELECT string_agg((content::text = '"+strings.ReplaceAll(awkward, "'", "''")+"')::text, ',') FROM tank.agent_messages"), "true,true")
	view, err := agentdb.View(ctx, s, "S2")
	must(t, err)
	equal(t, string(view[1].Content), awkward)
}

func TestAnalysisNumberIsTheNextFreeKey(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	for want := range 3 {
		number, err := agentdb.AnalysisNumber(ctx, s, "S1", "I1")
		must(t, err)
		equal(t, number, want)
		addInput(t, s, input("S1", contracts.KeyItem("I1", number), 1, 0), input("S1", contracts.KeyItem("I10", number+7), 1, 0))
	}
	takeKey(t, s, "S1", "item:I1:2")
	number, err := agentdb.AnalysisNumber(ctx, s, "S1", "I1")
	must(t, err)
	equal(t, number, 3)
	number, err = agentdb.AnalysisNumber(ctx, s, "S2", "I1")
	must(t, err)
	equal(t, number, 0)
}
