//go:build integration

package agentdb_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestAppendedMessagesGetTheNextPlace(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	equal(t, appendMessage(t, s, assistant("S1", now)), 1)
	stored := result("S1", "c1", "record_event", rows.ToolRefused, `{"text":"no","reason":"r"}`, now.Add(time.Second))
	equal(t, appendMessage(t, s, stored), 2)
	equal(t, appendMessage(t, s, assistant("S2", now)), 1)
	got, err := agentdb.Result(ctx, s, "S1", "c1")
	must(t, err)
	stored.Seq, stored.ID = ptr(int32(2)), got.ID
	if !reflect.DeepEqual(*got, stored) {
		t.Fatalf("got  %+v\nwant %+v", *got, stored)
	}
	for _, other := range [][2]string{{"S2", "c1"}, {"S1", "c2"}} {
		if missing, err := agentdb.Result(ctx, s, other[0], other[1]); err != nil || missing != nil {
			t.Fatalf("%v %v", missing, err)
		}
	}
	view, err := agentdb.View(ctx, s, "S1")
	must(t, err)
	if first := view[0]; *first.TokensIn != 5 || *first.TokensOut != 7 || first.DedupKey != nil || first.ToolStatus != nil {
		t.Fatalf("%+v", first)
	}
}

func TestParallelResultsGetDifferentPlaces(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""))
	const calls = 12
	places := make([]int32, calls)
	var group sync.WaitGroup
	for i := range calls {
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
				places[i], err = agentdb.Append(ctx, tx, result("S1", string(rune('a'+i)), "read", rows.ToolOK, `{}`, now))
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	slices.Sort(places)
	for i, place := range places {
		equal(t, place, int32(i+1))
	}
}

func TestASecondResultOfOneCallTakesItsEffectBack(t *testing.T) {
	s := testkit.Postgres(t)
	addEvent(t, s, "E1")
	addSession(t, s, openSession("S1", "E1"))
	appendMessage(t, s, result("S1", "c1", "record_event", rows.ToolOK, `{}`, now))
	refused(t, s, "UniqueViolation", "agent_messages_one_result_idx", func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tank.events SET statement = 'repeated'"); err != nil {
			return err
		}
		_, err := agentdb.Append(ctx, tx, result("S1", "c1", "record_event", rows.ToolOK, `{}`, now))
		return err
	})
	equal(t, text(t, s, "SELECT statement FROM tank.events"), "x")
}

func TestNULInTheNamesOfACallIsRemoved(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""))
	appendMessage(t, s, result("S1", "c\x001", "no\x00such\xed\xa0\x80", rows.ToolError, `{}`, now))
	for _, call := range []string{"c\x001", "c1"} {
		got, err := agentdb.Result(ctx, s, "S1", call)
		must(t, err)
		if got == nil || *got.CallID != "c1" || *got.Tool != "nosuch" {
			t.Fatalf("%q: %+v", call, got)
		}
	}
}

func TestTheDatabaseRefusesWrongMessages(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, openSession("S1", ""))
	unknown, summary, note := assistant("nope", now), assistant("S1", now), assistant("S1", now)
	summary.Kind, note.Kind = rows.MessageSummary, "NOTE"
	early := assistant("S1", now)
	early.ReplacesTo = ptr(int32(1))
	nameless, odd := result("S1", "c", "x", rows.ToolOK, `{}`, now), result("S1", "c", "x", "FINE", `{}`, now)
	nameless.CallID = nil
	for _, c := range []struct {
		message          rows.Message
		kind, constraint string
	}{
		{unknown, "ForeignKeyViolation", "agent_messages_session_id_fkey"},
		{summary, "CheckViolation", "agent_messages_summary_check"},
		{early, "CheckViolation", "agent_messages_summary_check"},
		{note, "CheckViolation", "agent_messages_kind_check"},
		{nameless, "CheckViolation", "agent_messages_tool_check"},
		{odd, "CheckViolation", "agent_messages_tool_status_check"},
	} {
		refused(t, s, c.kind, c.constraint, func(ctx context.Context, tx store.Tx) error {
			_, err := agentdb.Append(ctx, tx, c.message)
			return err
		})
	}
	keyless := input("S1", "", 1, 0)
	keyless.DedupKey = nil
	refused(t, s, "CheckViolation", "agent_messages_input_check", func(ctx context.Context, tx store.Tx) error {
		_, err := agentdb.AddInput(ctx, tx, keyless)
		return err
	})
}

func TestTheViewStartsWithTheNewestSummary(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""))
	view := func() string {
		t.Helper()
		found, err := agentdb.View(ctx, s, "S1")
		must(t, err)
		return seqs(found)
	}
	summarize := func(to int32) {
		m := assistant("S1", now)
		m.Kind, m.ReplacesTo = rows.MessageSummary, &to
		appendMessage(t, s, m)
	}
	equal(t, view(), "")
	addInput(t, s, input("S1", "item:A", 1, 0), input("S1", "item:B", 1, 0), input("S1", "item:waits", 1, 0))
	takeKey(t, s, "S1", "item:A")
	appendMessage(t, s, assistant("S1", now))
	takeKey(t, s, "S1", "item:B")
	appendMessage(t, s, assistant("S1", now))
	appendMessage(t, s, assistant("S2", now))
	equal(t, view(), "INPUT1 ASSISTANT2 INPUT3 ASSISTANT4")
	summarize(2)
	equal(t, view(), "SUMMARY5 INPUT3 ASSISTANT4")
	appendMessage(t, s, assistant("S1", now))
	summarize(3)
	appendMessage(t, s, assistant("S1", now))
	equal(t, view(), "SUMMARY7 ASSISTANT4 ASSISTANT6 ASSISTANT8")
}

func TestLastResultAndRefusals(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addSession(t, s, openSession("S1", ""), openSession("S2", ""), openSession("S3", ""))
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	appendMessage(t, s, result("S1", "c1", "publish_card", rows.ToolRefused, `{"reason":"one"}`, at(1)))
	appendMessage(t, s, result("S1", "c2", "publish_card", rows.ToolOK, `{}`, at(2)))
	appendMessage(t, s, result("S2", "c3", "publish_card", rows.ToolRefused, `{"reason":"two"}`, at(3)))
	appendMessage(t, s, result("S1", "c4", "publish_card", rows.ToolError, `{"text":"three"}`, at(4)))
	appendMessage(t, s, result("S1", "c5", "bash", rows.ToolError, `{}`, at(5)))
	appendMessage(t, s, result("S3", "c6", "publish_card", rows.ToolOK, `{}`, at(6)))
	last := func(sessions []string, tool string, statuses ...rows.ToolStatus) string {
		t.Helper()
		found, err := agentdb.LastResult(ctx, s, sessions, tool, statuses...)
		must(t, err)
		if found == nil {
			return ""
		}
		return *found.CallID
	}
	both := []string{"S1", "S2"}
	equal(t, last(both, "publish_card"), "c4")
	equal(t, last(both, "publish_card", rows.ToolOK, rows.ToolRefused), "c3")
	equal(t, last(both, "publish_card", rows.ToolOK), "c2")
	equal(t, last([]string{"S2"}, "publish_card", rows.ToolOK), "")
	equal(t, last(both, "nope"), "")
	equal(t, last(nil, "publish_card"), "")

	refusals, err := agentdb.Refusals(ctx, s, "S1", 1)
	must(t, err)
	want := []agentdb.Refusal{
		{Tool: "publish_card", Status: rows.ToolError, Content: json.RawMessage(`{"text":"three"}`), At: at(4)},
		{Tool: "bash", Status: rows.ToolError, Content: json.RawMessage(`{}`), At: at(5)},
	}
	if !reflect.DeepEqual(refusals, want) {
		t.Fatalf("got  %+v\nwant %+v", refusals, want)
	}
	refusals, err = agentdb.Refusals(ctx, s, "S1", 0)
	must(t, err)
	equal(t, len(refusals), 3)
	equal(t, refusals[0].Status, rows.ToolRefused)
}

func TestOnlyMessagesOfSessionsClosedLongAgoAreDeleted(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	limit := now.Add(-90 * 24 * time.Hour)
	ended := func(id string, status rows.SessionStatus, at time.Time) rows.Session {
		session := openSession(id, "")
		session.Status, session.ClosedAt = status, &at
		return session
	}
	addSession(t, s, ended("old", rows.SessionClosed, limit.Add(-time.Second)), ended("limit", rows.SessionClosed, limit),
		ended("failed", rows.SessionFailed, limit.Add(-time.Hour)), openSession("open", ""))
	for _, id := range []string{"old", "old", "old", "limit", "failed", "open"} {
		appendMessage(t, s, assistant(id, limit.Add(-time.Hour)))
	}
	for _, want := range []int64{2, 1, 0} {
		deleted, err := agentdb.DeleteOld(ctx, s, limit, 2)
		must(t, err)
		equal(t, deleted, want)
	}
	equal(t, text(t, s, "SELECT string_agg(session_id, ' ' ORDER BY session_id) FROM tank.agent_messages"), "failed limit open")
	equal(t, text(t, s, "SELECT count(*)::text FROM tank.agent_sessions"), "4")
}
