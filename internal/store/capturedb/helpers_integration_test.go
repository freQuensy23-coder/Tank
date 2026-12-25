//go:build integration

package capturedb_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type event struct {
	ID        string     `json:"event_id"`
	Class     *string    `json:"class"`
	KnownAt   time.Time  `json:"known_to_us_at"`
	PublicAt  *time.Time `json:"public_at"`
	EventTime *time.Time `json:"event_time"`
	Verified  bool       `json:"state_verified"`
}

type protection struct {
	EventID   string    `json:"event_id"`
	TokenID   string    `json:"token_id"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

func execute(t *testing.T, s *store.Store, sql string, args pgx.NamedArgs) {
	t.Helper()
	if _, err := s.Exec(testkit.Context(t), sql, args); err != nil {
		t.Fatal(err)
	}
}

func addEvents(t *testing.T, s *store.Store, events ...event) {
	t.Helper()
	for _, e := range events {
		execute(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, event_time, public_at, known_at, last_news_at, class, major_at)
VALUES (@id, 'x', 'OPEN', 'x', @verified, 'HIGH', @event::timestamptz, @public::timestamptz, @known::timestamptz, @known::timestamptz, @class,
  CASE WHEN @class::text IN ('MAJOR', 'STRUCTURAL_SHOCK') THEN @known::timestamptz END)`, pgx.NamedArgs{
			"id": e.ID, "verified": e.Verified, "event": e.EventTime, "public": e.PublicAt, "known": e.KnownAt, "class": e.Class,
		})
		execute(t, s, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES (@id, 1, 'FULL', 'LOW', '{}', '{}', '{}', '{}', false, 'x', @known::timestamptz)`, pgx.NamedArgs{"id": e.ID, "known": e.KnownAt})
	}
}

func holdRecordedCalls(t *testing.T, s *store.Store, calls []protection) {
	t.Helper()
	execute(t, s, `UPDATE tank.watches SET status = 'CANCELLED' WHERE text = 'recorded call'`, nil)
	for _, c := range calls {
		if c.Status == "OPEN" {
			execute(t, s, `INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at)
VALUES (gen_random_uuid()::text, @event, @token, 'METRIC', 'ANALYST', 'recorded call', '{}', @now::timestamptz + interval '1 year', 'ARMED', @now::timestamptz)`,
				pgx.NamedArgs{"event": c.EventID, "token": c.TokenID, "now": testkit.Now()})
		}
	}
}

func addWatches(t *testing.T, s *store.Store, watches []protection) {
	t.Helper()
	for _, w := range watches {
		execute(t, s, `INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at)
VALUES (gen_random_uuid()::text, @event, @token, 'METRIC', 'ANALYST', 'x', '{}', @expires::timestamptz, @status, @now::timestamptz)`,
			pgx.NamedArgs{"event": w.EventID, "token": w.TokenID, "expires": w.ExpiresAt, "status": w.Status, "now": testkit.Now()})
	}
}

func save(t *testing.T, s *store.Store, target rows.Target, now time.Time) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return capturedb.SaveTarget(ctx, tx, target, now) })
}

func inTx(t *testing.T, s *store.Store, run func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	if err := s.InTx(testkit.Context(t), run); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, s *store.Store, eventID, tokenID string) rows.Target {
	t.Helper()
	target, err := capturedb.Target(testkit.Context(t), s, eventID, tokenID)
	if err != nil || target == nil {
		t.Fatalf("%v %v", target, err)
	}
	return *target
}

func at(hours float64) *time.Time {
	moment := testkit.Now().Add(time.Duration(hours * float64(time.Hour)))
	return &moment
}
