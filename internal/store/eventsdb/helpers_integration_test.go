//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var at = time.Date(2020, time.March, 1, 12, 0, 0, 123456000, time.UTC)

func ptr[T any](v T) *T { return &v }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func exec(t *testing.T, q store.Querier, sql string, args ...any) {
	t.Helper()
	_, err := q.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func text(t *testing.T, q store.Querier, sql string) string {
	t.Helper()
	found, err := store.Collect[string](testkit.Context(t), q, sql, nil)
	must(t, err)
	return strings.Join(found, ", ")
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func expect[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	left, err := json.Marshal(got)
	must(t, err)
	right, err := json.Marshal(want)
	must(t, err)
	if string(left) != string(right) {
		t.Fatalf("%s:\ngot  %s\nwant %s", what, left, right)
	}
}

func refusedBy(t *testing.T, err error, name string) {
	t.Helper()
	var state *pgconn.PgError
	if !errors.As(err, &state) || state.ConstraintName != name && state.ColumnName != name {
		t.Fatalf("got %v, want a refusal by %s", err, name)
	}
}

func event(id string) rows.Event {
	return rows.Event{
		EventID: id, Statement: "statement of " + id, TokenIDs: []string{"AAVE"}, Entities: []rows.Entity{},
		Lifecycle: rows.LifecycleOpen, KnownAt: at, LastNewsAt: at,
	}
}

func addEvents(t *testing.T, s *store.Store, ids ...string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, id := range ids {
			if err := eventsdb.Create(ctx, tx, event(id)); err != nil {
				return err
			}
		}
		return nil
	})
}

func addItem(t *testing.T, s *store.Store, id, eventID string, observed time.Time) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, event_id)
VALUES ($1::text, 'S14', $1::text, $3::timestamptz, 'WITH_AGENT', $2)`, id, eventID, observed)
}

func addSession(t *testing.T, s *store.Store, id, eventID string) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, $2, 'OPEN', $3::timestamptz, $3::timestamptz, '{}', 'm', 'p')`, id, eventID, at)
}

func decision(id, eventID, sessionID string, send bool, created time.Time) rows.Decision {
	d := rows.Decision{
		DecisionID: id, EventID: eventID, SessionID: sessionID, NewsKey: "item:" + id, Send: send, Reason: "reason of " + id,
		Model: "m", PromptVersion: "p", Build: "b1", CreatedAt: created,
	}
	if send {
		d.Text, d.SourceURL = ptr("text of "+id), ptr("https://example.com/"+id)
	}
	return d
}

func addDecisions(t *testing.T, s *store.Store, all ...rows.Decision) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, d := range all {
			if err := eventsdb.AddDecision(ctx, tx, d); err != nil {
				return err
			}
		}
		return nil
	})
}

func milestone(id, eventID, name string, due time.Time) rows.Milestone {
	return rows.Milestone{
		MilestoneID: id, EventID: eventID, Text: name, SourceID: ptr("S14"), DueAt: due, Status: rows.MilestoneArmed, CreatedAt: at,
	}
}

func addMilestones(t *testing.T, s *store.Store, all ...rows.Milestone) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, m := range all {
			if err := eventsdb.AddMilestone(ctx, tx, m); err != nil {
				return err
			}
		}
		return nil
	})
}

func set(t *testing.T, s *store.Store, id string, to rows.MilestoneStatus, now time.Time) (changed bool) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		changed, err = eventsdb.SetMilestone(ctx, tx, id, to, now)
		return err
	})
	return changed
}

func milestoneStates(t *testing.T, s *store.Store) string {
	t.Helper()
	return text(t, s, `SELECT concat_ws(' ', milestone_id, event_id, status) FROM tank.milestones ORDER BY milestone_id COLLATE "C"`)
}

func mergeInto(t *testing.T, s *store.Store, survivor, absorbed string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Merge(ctx, tx, survivor, absorbed) })
}

func analysis(id, eventID string) rows.Analysis {
	return rows.Analysis{
		AnalysisID: id, EventID: eventID, TokenID: "AAVE", Cutoff: at, CreatedAt: at,
		Truth: record.Record{"windows": record.Record{}}, Build: "b1",
	}
}
