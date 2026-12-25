//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
		EventID: id, Statement: "statement of " + id, TokenIDs: []string{"AAVE"}, Lifecycle: rows.LifecycleOpen,
		Stage: "LIVE", Certainty: "HIGH", KnownAt: at, LastNewsAt: at,
	}
}

func addEvents(t *testing.T, s *store.Store, ids ...string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, id := range ids {
			if err := eventsdb.Insert(ctx, tx, event(id)); err != nil {
				return err
			}
		}
		return nil
	})
}

func addItem(t *testing.T, s *store.Store, id string) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
VALUES ($1::text, 'S14', $1::text, $2::timestamptz, 'WITH_AGENT')`, id, at)
}

func reading(id, eventID, itemID string, created time.Time) rows.Reading {
	return rows.Reading{
		ReadingID: id, EventID: eventID, ItemID: itemID, Link: rows.LinkOrigin, CreatedAt: created,
		Facts: []rows.Fact{{ID: id + ".1", Type: "STATE", Quote: "quote of " + id}},
	}
}

func addReadings(t *testing.T, s *store.Store, all ...rows.Reading) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, r := range all {
			if err := eventsdb.AddReading(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

func condition(id, eventID, tokenID string) rows.Watch {
	return rows.Watch{
		WatchID: id, EventID: eventID, TokenID: &tokenID, Kind: rows.WatchMetric, Origin: "DECISION",
		Role: ptr("INVALIDATION"), Text: "Hourly close below 270", ExpiresAt: at.Add(7 * 24 * time.Hour),
		Expr:   record.Record{"metric": "price.close_vs_level", "op": "<", "value": 270.0},
		Status: rows.WatchArmed, CreatedAt: at,
	}
}

func dated(kind rows.WatchKind, id, eventID, name string, due time.Time) rows.Watch {
	return rows.Watch{
		WatchID: id, EventID: eventID, Kind: kind, Origin: "ANALYST", Text: name, SourceID: ptr("S14"),
		DueAt: &due, ExpiresAt: due.Add(2 * time.Hour), Status: rows.WatchArmed, CreatedAt: at,
	}
}

func addWatches(t *testing.T, s *store.Store, all ...rows.Watch) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, w := range all {
			if err := eventsdb.AddWatch(ctx, tx, w); err != nil {
				return err
			}
		}
		return nil
	})
}

func analysis(id, eventID, tokenID string, cutoff, created time.Time) rows.Analysis {
	return rows.Analysis{
		AnalysisID: id, EventID: eventID, TokenID: tokenID, Cutoff: cutoff, CreatedAt: created,
		Truth: record.Record{"windows": record.Record{}}, Build: "b1",
	}
}

func addAnalyses(t *testing.T, s *store.Store, all ...rows.Analysis) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, a := range all {
			if err := eventsdb.AddAnalysis(ctx, tx, a); err != nil {
				return err
			}
		}
		return nil
	})
}

func card(eventID string, version int32, kind rows.CardKind, created time.Time) rows.Card {
	return rows.Card{
		EventID: eventID, Version: version, Kind: kind, Class: rows.ClassMajor, TokenIDs: []string{"AAVE"},
		Body: rows.CardBody{Text: "START AAVE"}, Evidence: record.Record{}, Build: "b1", CreatedAt: created,
	}
}

func addCard(t *testing.T, s *store.Store, c rows.Card, status string) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.AddCard(ctx, tx, c); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO tank.telegram_messages
	(direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, created_at)
VALUES ('OUT', 'CARD', $1, -100, $2::int + 500, $3, $2::int, $4, $5::timestamptz)`,
			rows.TelegramKeyCard(c.EventID, c.Version), c.Version, c.EventID, status, c.CreatedAt)
		return err
	})
}

func call(id, eventID, tokenID string, version int32, opened time.Time) rows.Call {
	return rows.Call{CallID: id, EventID: eventID, TokenID: tokenID, CardVersion: version, OpenedAt: opened}
}

func openCall(ctx context.Context, tx store.Tx, c rows.Call) (opened bool, err error) {
	added, err := store.Affected(ctx, tx, `INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at)
VALUES (@id, @event, @token, @version, @opened::timestamptz) ON CONFLICT DO NOTHING`, pgx.NamedArgs{
		"id": c.CallID, "event": c.EventID, "token": c.TokenID, "version": c.CardVersion, "opened": c.OpenedAt,
	})
	return added == 1, err
}

func startCall(t *testing.T, s *store.Store, c rows.Call) bool {
	t.Helper()
	var opened bool
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		opened, err = openCall(ctx, tx, c)
		return err
	})
	return opened
}

func watchIDs(watches []rows.Watch) string {
	ids := make([]string, len(watches))
	for i, w := range watches {
		ids[i] = w.WatchID
	}
	return strings.Join(ids, " ")
}
