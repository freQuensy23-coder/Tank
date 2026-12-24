//go:build integration

package telegramdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	alerts int64 = -100
	ops    int64 = -200
	delay        = 15 * time.Second
)

var now = testkit.Now()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func exec(t *testing.T, q store.Querier, sql string, args ...any) {
	t.Helper()
	_, err := q.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func refused(t *testing.T, s *store.Store, kind, constraint string, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	err := s.InTx(testkit.Context(t), fn)
	var kinded fault.Kinded
	if !errors.As(err, &kinded) || kinded.ErrorKind() != kind || !strings.Contains(err.Error(), constraint) {
		t.Fatalf("got error %v, want %s with %q", err, kind, constraint)
	}
}

func prepared(t *testing.T) *store.Store {
	t.Helper()
	s := testkit.Postgres(t)
	exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
SELECT 'E' || n, 'x', 'OPEN', 'LIVE', false, 'LOW', now(), now() FROM generate_series(1, 2) n`)
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
SELECT 'S' || n, 'E' || n, 'OPEN', now(), now(), '{}', 'm', 'p' FROM generate_series(1, 2) n`)
	exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
SELECT 'I' || n, 'S14', n::text, now(), 'NEW' FROM generate_series(1, 3) n`)
	return s
}

func addCard(t *testing.T, s *store.Store, event string, version int32, kind rows.CardKind, immediate bool, due time.Duration) int64 {
	t.Helper()
	exec(t, s, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ($1, $2, $3, 'MAJOR', '{}', '{}', '{}', '{}', $4, 'b', $5)`, event, version, string(kind), immediate, now)
	return enqueue(t, s, rows.TelegramMessage{
		Kind: rows.TelegramCard, DedupKey: rows.TelegramKeyCard(event, version), ChatID: alerts, EventID: &event,
		CardVersion: &version, NextAttemptAt: now.Add(due), CreatedAt: now,
	})
}

func enqueue(t *testing.T, s *store.Store, m rows.TelegramMessage) int64 {
	t.Helper()
	var id int64
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		added, inserted, err := telegramdb.Enqueue(ctx, tx, m)
		if err == nil && !inserted {
			t.Errorf("%s was not queued", m.DedupKey)
		}
		id = added
		return err
	})
	return id
}

func answer(question int64, part int, session *string) rows.TelegramMessage {
	content, _ := json.Marshal(rows.AnswerContent{Text: "t" + strconv.Itoa(part), Question: question, Part: part, Parts: 3})
	m := rows.TelegramMessage{
		Kind: rows.TelegramAnswer, DedupKey: rows.TelegramKeyAnswer(question, part), ChatID: ops, SessionID: session,
		Content: content, CreatedAt: now,
	}
	if part == 0 {
		m.ReplyTo = ptr(9000 + question)
	}
	return m
}

func notice(key string) rows.TelegramMessage {
	return rows.TelegramMessage{
		Kind: rows.TelegramNotice, DedupKey: key, ChatID: ops, Content: json.RawMessage(`{"text":"x"}`), CreatedAt: now,
	}
}

func touch(t *testing.T, s *store.Store, at time.Time, items ...string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return telegramdb.Touch(ctx, tx, items, ops, delay, at)
	})
}

func due(t *testing.T, s *store.Store, lane telegramdb.Lane, at time.Time) *rows.TelegramMessage {
	t.Helper()
	row, err := telegramdb.Due(testkit.Context(t), s, lane, at)
	must(t, err)
	return row
}

func dueKey(t *testing.T, s *store.Store, lane telegramdb.Lane, at time.Time) string {
	t.Helper()
	if row := due(t, s, lane, at); row != nil {
		return row.DedupKey
	}
	return ""
}

func get(t *testing.T, s *store.Store, id int64) rows.TelegramMessage {
	t.Helper()
	row, err := telegramdb.Get(testkit.Context(t), s, id)
	must(t, err)
	if row == nil {
		t.Fatalf("no row %d", id)
	}
	return *row
}

func sent(t *testing.T, s *store.Store, id, message int64, rev int32, at time.Time) (first bool, status rows.TelegramStatus) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		first, status, err = telegramdb.SetSent(ctx, tx, id, message, rev, at)
		return err
	})
	return first, status
}

func failed(t *testing.T, s *store.Store, id int64, rev int32, reason string, final bool, retryAfter time.Duration) rows.TelegramStatus {
	t.Helper()
	var status rows.TelegramStatus
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		status, err = telegramdb.SetFailed(ctx, tx, id, rev, reason, final, retryAfter, now)
		return err
	})
	return status
}

func waitForLock(t *testing.T, s *store.Store) {
	t.Helper()
	testkit.Eventually(t, 10*time.Second, func() bool {
		n, _, err := store.One[int](testkit.Context(t), s, `SELECT count(*) FROM pg_locks WHERE NOT granted
  AND pid IN (SELECT pid FROM pg_stat_activity WHERE datname = current_database())`, pgx.NamedArgs{})
		must(t, err)
		return n > 0
	})
}
