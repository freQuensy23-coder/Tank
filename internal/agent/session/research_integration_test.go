//go:build integration

package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const researchTurns = `SELECT ` + keyBySeq + ` || ' ' || coalesce(content->'payload'->>'turn_minutes', '-') || ' ' ||
  coalesce(content->'payload'->>'interruptions', '0') || CASE WHEN content->'payload'->>'final' = 'true' THEN ' final' ELSE '' END ||
  CASE WHEN content->'payload'->>'undisturbed' = 'true' THEN ' undisturbed' ELSE '' END
FROM tank.agent_messages WHERE dedup_key LIKE 'research:%' ORDER BY id`

func (w *world) heldTurn(s *Service, id, key string) {
	w.t.Helper()
	testkit.Eventually(w.t, patience, func() bool {
		turns := w.ran()
		if len(turns) == 0 {
			return false
		}
		last := turns[len(turns)-1]
		return last.Session.SessionID == id && w.session(id).TurnStartedAt != nil &&
			w.list(`SELECT `+keyBySeq+` FROM tank.agent_messages WHERE id = @id`, pgx.NamedArgs{"id": last.Input.ID}) == key
	})
}

func holdResearch(ctx context.Context, turn contracts.Turn) (string, error) {
	if turn.Kind != contracts.Research {
		return "", nil
	}
	<-ctx.Done()
	return "", ctx.Err()
}

func TestNewsInterruptsAResearchTwiceAndAReaderAlways(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, research("E"))
	w.onRun(holdResearch)
	stop := w.start(s)
	defer stop()
	w.heldTurn(s, id, "research:E")
	w.clock.Advance(4 * time.Minute)
	w.mustPost(s, fired("E", "1"))
	w.heldTurn(s, id, "research:E:1")
	w.clock.Advance(4 * time.Minute)
	w.mustPost(s, fired("E", "2"))
	w.heldTurn(s, id, "research:E:3")
	w.mustPost(s, fired("E", "3"))
	time.Sleep(150 * time.Millisecond)
	same(t, w.waiting(id), "watch:3")
	if w.session(id).TurnStartedAt == nil {
		t.Fatal("news interrupted one research for the third time")
	}
	w.mustPost(s, question(id, 7))
	w.heldTurn(s, id, "research:E:5")
	same(t, w.read(id), "research:E | watch:1 | research:E:1 | watch:2 | research:E:3 | telegram:7 | watch:3 | research:E:5")
	same(t, w.list(researchTurns, nil), "research:E - 0 | research:E:1 30 1 | research:E:3 30 2 undisturbed | research:E:5 30 2 undisturbed")
}

func TestTheResearchTimeIsBoundedOverItsContinuations(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, research("E"))
	w.onRun(holdResearch)
	stop := w.start(s)
	defer stop()
	w.heldTurn(s, id, "research:E")
	w.clock.Advance(25 * time.Minute)
	w.mustPost(s, fired("E", "1"))
	w.heldTurn(s, id, "research:E:1")
	w.clock.Advance(20*time.Minute - time.Second)
	time.Sleep(100 * time.Millisecond)
	same(t, w.read(id), "research:E | watch:1 | research:E:1")
	w.clock.Advance(time.Second)
	w.heldTurn(s, id, "research:E:3")
	same(t, w.list(researchTurns, nil), "research:E - 0 | research:E:1 20 1 | research:E:3 5 1 final undisturbed")
	w.mustPost(s, fired("E", "2"))
	w.clock.Advance(5*time.Minute - time.Second)
	time.Sleep(100 * time.Millisecond)
	same(t, w.waiting(id), "watch:2")
	w.clock.Advance(time.Second)
	testkit.Eventually(t, patience, func() bool { return w.waiting(id) == "" && s.loop.Idle() })
	same(t, w.read(id), "research:E | watch:1 | research:E:1 | research:E:3 | watch:2")
}

func TestAResearchWithoutAReportGetsExactlyOneFinalTurn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	id := w.mustPost(s, research("E"))
	w.settle(s)
	same(t, w.read(id), "research:E | research:E:1")
	same(t, w.list(researchTurns, nil), "research:E - 0 | research:E:1 5 0 final undisturbed")

	published := w.mustPost(s, research("F"))
	w.onRun(func(context.Context, contracts.Turn) (string, error) {
		w.telegramReport("F")
		return "", nil
	})
	w.settle(s)
	same(t, w.read(published), "research:F")
}

func TestAReaderMayInterruptTheFinalTurnWithoutLosingTheRestOfItsTime(t *testing.T) {
	rules := researchRules{turn: 30, total: 45, final: 5, interruptions: 2}
	final := rows.ResearchPayload{Final: true, Undisturbed: true, TurnMinutes: 5}
	if next := rules.next(final, 2, true, true); next == nil || !next.Final || next.TurnMinutes != 3 {
		t.Fatalf("%+v", next)
	}
	if next := rules.next(final, 5, true, true); next != nil {
		t.Fatalf("%+v", next)
	}
	if next := rules.next(final, 1, false, false); next != nil {
		t.Fatalf("%+v", next)
	}
	if next := rules.next(rows.ResearchPayload{}, 41, true, false); next == nil || !next.Final {
		t.Fatalf("%+v", next)
	}
}

func TestOnlyAResearchTurnAsksForMoreEffort(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.telegramReport("E")
	w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.settle(s)
	w.clock.Advance(pauseAfterFailure)
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", nil })
	w.settle(w.service())
	w.mustPost(s, wake("E", 0))
	w.settle(s)
	w.mustPost(s, fired("E", "1"))
	w.settle(s)
	var asked []string
	for _, turn := range w.ran() {
		asked = append(asked, string(turn.Kind)+":"+turn.Effort)
	}
	same(t, strings.Join(asked, " "), "RESEARCH:high RESEARCH:high SCHEDULE_WAKE: CONDITION_FIRED:")
}

func (w *world) merge(s *Service, survivor, absorbed string) {
	w.t.Helper()
	w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, survivor, absorbed) })
}

func TestTheSurvivorOfAMergeInheritsTheDroppedResearch(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("A", "B", "C", "D", "E", "F", "G", "H")
	inherited := func(survivor string) string {
		return w.list(`SELECT m.dedup_key || ' ' || (m.content->'payload'->>'event_id') FROM tank.agent_messages m
JOIN tank.agent_sessions s USING (session_id) WHERE s.event_id = '`+survivor+`' AND m.dedup_key LIKE 'research:%'`, nil)
	}
	w.mustPost(s, research("A"))
	w.merge(s, "B", "A")
	same(t, inherited("B"), "research:B B")
	posted, err := w.post(s, research("B"))
	must(t, err)
	if !posted.Duplicate {
		t.Fatal("the first card of the survivor asks for a second research")
	}

	w.mustPost(s, research("C"))
	w.telegramReport("C")
	w.merge(s, "D", "C")
	same(t, inherited("D"), "")

	w.mustPost(s, fired("E", "1"))
	w.merge(s, "F", "E")
	same(t, inherited("F"), "")

	w.mustPost(s, research("G"))
	w.telegramReport("H")
	w.merge(s, "H", "G")
	same(t, inherited("H"), "")
}

func TestAResearchTurnThatMergesItsEventHandsTheResearchOver(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	id := w.mustPost(s, research("E"))
	first := true
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if first {
			first = false
			w.merge(s, "F", "E")
			w.mergeEvent("E", "F")
			w.telegramReport("F")
		}
		return "", nil
	})
	w.settle(s)
	same(t, w.read(id), "research:E")
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
WHERE s.event_id = 'F' ORDER BY m.seq`, nil), "merge:E | research:F")
}
