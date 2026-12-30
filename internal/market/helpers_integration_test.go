//go:build integration

package market

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	uni = "uniswap:UNI"
	btc = "bitcoin:BTC"
	crv = "curve:CRV"
)

type event struct {
	ID      string    `json:"event_id"`
	KnownAt time.Time `json:"known_at"`
	Sent    bool      `json:"sent"`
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
		args := pgx.NamedArgs{"id": e.ID, "known": e.KnownAt, "send": e.Sent}
		execute(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
VALUES (@id, 'x', 'OPEN', @known::timestamptz, @known::timestamptz)`, args)
		execute(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('SES-' || @id::text, @id::text, 'OPEN', @known::timestamptz, @known::timestamptz, '{}', 'm', 'p')`, args)
		execute(t, s, `INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, text, reason, model, prompt_version, build, created_at)
VALUES ('DEC-' || @id::text, @id::text, 'SES-' || @id::text, 'item:' || @id::text, @send::bool, CASE WHEN @send::bool THEN 't' END, 'r', 'm', 'p', 'b', @known::timestamptz)`, args)
	}
}

func addOrder(t *testing.T, s *store.Store, o order, anchor time.Time) {
	t.Helper()
	execute(t, s, `INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor)
VALUES (@event, @token, @from::timestamptz, @until::timestamptz, @anchor::timestamptz)`, pgx.NamedArgs{
		"event": o.EventID, "token": o.TokenID, "from": o.ActiveFrom, "until": o.ExpiresAt, "anchor": anchor,
	})
}

func setBackfill(t *testing.T, s *store.Store, eventID, tokenID string, status rows.BackfillStatus, reason *string, finishedAt *time.Time) {
	t.Helper()
	execute(t, s, `UPDATE tank.capture_targets SET backfill_status = @status, backfill_reason = @reason, backfill_finished_at = @finished::timestamptz
WHERE event_id = @event AND token_id = @token`, pgx.NamedArgs{
		"event": eventID, "token": tokenID, "status": string(status), "reason": reason, "finished": finishedAt,
	})
}

func target(t *testing.T, s *store.Store, eventID, tokenID string) rows.Target {
	t.Helper()
	found, err := capturedb.Target(testkit.Context(t), s, eventID, tokenID)
	if err != nil || found == nil {
		t.Fatalf("%v %v", found, err)
	}
	return *found
}

func inTx(t *testing.T, s *store.Store, run func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	if err := s.InTx(testkit.Context(t), run); err != nil {
		t.Fatal(err)
	}
}

func insert(t *testing.T, series *clickhouse.Client, recordedAt time.Time, listed ...marketdata.Row) {
	t.Helper()
	if err := marketdb.Insert(testkit.Context(t), series, series.Database(), listed[0].Table(), listed, recordedAt, 1); err != nil {
		t.Fatal(err)
	}
}

func dec(t *testing.T, text string) pydec.Dec {
	t.Helper()
	value, err := pydec.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func moment(hours float64) time.Time {
	return testkit.Now().Add(time.Duration(hours * float64(time.Hour)))
}

func pointer[T any](value T) *T { return &value }

func liveHarness(t *testing.T) *harness {
	t.Helper()
	gen := generationOf(t, settings(false), smallDocuments())
	return newHarness(t, testkit.Postgres(t), testkit.ClickHouse(t), gen)
}
