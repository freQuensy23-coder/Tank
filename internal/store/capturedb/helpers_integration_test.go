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
	ID   string `json:"event_id"`
	Sent bool   `json:"sent"`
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
		args := pgx.NamedArgs{"id": e.ID, "now": testkit.Now()}
		execute(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
VALUES (@id, 'x', 'OPEN', @now::timestamptz, @now::timestamptz)`, args)
		execute(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('SES-' || @id::text, @id::text, 'OPEN', @now::timestamptz, @now::timestamptz, '{}', 'm', 'p')`, args)
		decide(t, s, e.ID, e.Sent)
	}
}

func decide(t *testing.T, s *store.Store, eventID string, send bool) {
	t.Helper()
	execute(t, s, `INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, text, reason, model, prompt_version, build, created_at)
SELECT 'DEC-' || @id::text || n, @id::text, 'SES-' || @id::text, 'item:' || n, @send::bool, CASE WHEN @send::bool THEN 't' END, 'r', 'm', 'p', 'b', @now::timestamptz
FROM (SELECT count(*) AS n FROM tank.decisions) d`, pgx.NamedArgs{"id": eventID, "send": send, "now": testkit.Now()})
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
