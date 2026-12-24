//go:build integration

package market

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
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

func setCalls(t *testing.T, s *store.Store, calls []protection) {
	t.Helper()
	execute(t, s, `UPDATE tank.calls SET closed_at = opened_at, closed_by = 'EXIT' WHERE closed_at IS NULL`, nil)
	for _, c := range calls {
		if c.Status == "OPEN" {
			execute(t, s, `INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at)
VALUES (gen_random_uuid()::text, @event, @token, 1, @now::timestamptz)`, pgx.NamedArgs{"event": c.EventID, "token": c.TokenID, "now": testkit.Now()})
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

func addOrder(t *testing.T, s *store.Store, o order, anchor time.Time) {
	t.Helper()
	execute(t, s, `INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, expires_at, anchor)
VALUES (@event, @token, 1, @from::timestamptz, @until::timestamptz, @anchor::timestamptz)`, pgx.NamedArgs{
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

func ordered(tokens ...string) []contracts.TokenPriority {
	var listed []contracts.TokenPriority
	for _, token := range tokens {
		listed = append(listed, contracts.TokenPriority{TokenID: token})
	}
	return listed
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
