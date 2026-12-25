//go:build integration

package watchtest

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var ErrRefused = errors.New("the session refused the message")

type Read struct {
	EventID, TokenID string
	Moment           contracts.Moment
	Needed           []condexpr.Requirement
}

type Truth struct {
	contracts.Truth
	Answer  func(ctx context.Context, r Read) (record.Record, error)
	Repeat  func(ctx context.Context, eventID, tokenID string, cutoff time.Time) error
	mu      sync.Mutex
	reads   []Read
	repeats []eventsdb.Refresh
}

func (t *Truth) Conditions(ctx context.Context, eventID, tokenID string, m contracts.Moment, needed []condexpr.Requirement) (record.Record, error) {
	read := Read{EventID: eventID, TokenID: tokenID, Moment: m, Needed: needed}
	t.mu.Lock()
	t.reads = append(t.reads, read)
	t.mu.Unlock()
	return t.Answer(ctx, read)
}

func (t *Truth) Refresh(ctx context.Context, eventID, tokenID string, cutoff time.Time) error {
	t.mu.Lock()
	t.repeats = append(t.repeats, eventsdb.Refresh{EventID: eventID, TokenID: tokenID, Cutoff: cutoff})
	t.mu.Unlock()
	if t.Repeat == nil {
		return nil
	}
	return t.Repeat(ctx, eventID, tokenID, cutoff)
}

func (t *Truth) Reads() []Read {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.reads)
}

func (t *Truth) Repeats() []eventsdb.Refresh {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.repeats)
}

type Sessions struct {
	contracts.Sessions
	Clock clock.Clock
	IDs   clock.IDGen
	After func(ctx context.Context, tx store.Tx) error

	mu      sync.Mutex
	refused map[string]bool
	wakes   int
}

func (s *Sessions) Refuse(eventID string, refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[string]bool{}
	}
	s.refused[eventID] = refuse
}

func (s *Sessions) Wakes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wakes
}

func (s *Sessions) Post(ctx context.Context, tx store.Tx, in contracts.Input) (contracts.Posted, error) {
	event, err := eventsdb.LockSurvivor(ctx, tx, in.To.EventID)
	if err != nil {
		return contracts.Posted{}, err
	}
	s.mu.Lock()
	refused := s.refused[event.EventID]
	s.mu.Unlock()
	if refused {
		return contracts.Posted{}, ErrRefused
	}
	open, err := agentdb.OpenFor(ctx, tx, event.EventID)
	if err != nil {
		return contracts.Posted{}, err
	}
	now := s.Clock.Now()
	if open == nil {
		open = &rows.Session{
			SessionID: s.IDs.NewID("SES"), EventID: &event.EventID, Status: rows.SessionOpen, OpenedAt: now,
			LastInputAt: now, Model: "m", PromptVersion: "p",
		}
		if err := agentdb.AddSession(ctx, tx, *open); err != nil {
			return contracts.Posted{}, err
		}
	}
	locked, err := agentdb.LockSessions(ctx, tx, open.SessionID)
	if err != nil {
		return contracts.Posted{}, err
	}
	if in.IfIdle {
		waiting, err := agentdb.Waiting(ctx, tx, open.SessionID)
		if err != nil {
			return contracts.Posted{}, err
		}
		if session := locked[open.SessionID]; session.TurnStartedAt != nil || session.TurnAttempts > 0 || len(waiting) > 0 {
			return contracts.Posted{SessionID: open.SessionID, Skipped: true}, nil
		}
	}
	content, err := json.Marshal(rows.InputContent{Payload: in.Payload})
	if err != nil {
		return contracts.Posted{}, err
	}
	added, err := agentdb.AddInput(ctx, tx, rows.Message{
		SessionID: open.SessionID, DedupKey: &in.Key, Priority: in.Priority, Content: content, CreatedAt: now,
	})
	tx.AfterCommit(func(context.Context) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.wakes++
	})
	if err == nil && s.After != nil {
		err = s.After(ctx, tx)
	}
	return contracts.Posted{SessionID: open.SessionID, Duplicate: !added}, err
}

type Message struct {
	EventID, Key string
	Priority     int16
	Payload      json.RawMessage
}

func Messages(t testing.TB, q store.Querier) []Message {
	t.Helper()
	found, err := store.Collect[Message](testkit.Context(t), q, `SELECT s.event_id, m.dedup_key AS key, m.priority,
	m.content->'payload' AS payload FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
WHERE m.kind = 'INPUT' ORDER BY m.id`, nil)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func Keys(t testing.TB, q store.Querier) []string {
	t.Helper()
	keys := []string{}
	for _, message := range Messages(t, q) {
		keys = append(keys, message.Key)
	}
	return keys
}

func Must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Exec(t testing.TB, q store.Querier, sql string, args ...any) {
	t.Helper()
	_, err := q.Exec(testkit.Context(t), sql, args...)
	Must(t, err)
}

func Text(t testing.TB, q store.Querier, sql string) string {
	t.Helper()
	found, _, err := store.One[string](testkit.Context(t), q, sql, nil)
	Must(t, err)
	return found
}

func AddEvent(t testing.TB, s *store.Store, id string, at time.Time) {
	t.Helper()
	Must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Insert(ctx, tx, rows.Event{
			EventID: id, Statement: "statement of " + id, TokenIDs: []string{"T"}, Lifecycle: rows.LifecycleOpen,
			Stage: "LIVE", Certainty: "HIGH", KnownAt: at, LastNewsAt: at,
		})
	}))
}

func AddWatches(t testing.TB, s *store.Store, watches ...rows.Watch) {
	t.Helper()
	Must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, w := range watches {
			if err := eventsdb.AddWatch(ctx, tx, w); err != nil {
				return err
			}
		}
		return nil
	}))
}
