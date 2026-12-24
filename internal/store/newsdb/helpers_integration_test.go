//go:build integration

package newsdb_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var now = testkit.Now()

func ptr[T any](v T) *T { return &v }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func exec(t *testing.T, s *store.Store, sql string, args ...any) {
	t.Helper()
	_, err := s.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func change(t *testing.T, s *store.Store, want bool, fn func(ctx context.Context, tx store.Tx) (bool, error)) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		changed, err := fn(ctx, tx)
		if err == nil && changed != want {
			t.Errorf("changed %v, want %v", changed, want)
		}
		return err
	})
}

func news(id string) rows.Item {
	return rows.Item{
		ItemID: id, SourceID: "S01", ExternalID: "ext-" + id, Status: rows.ItemNew, ObservedAt: now,
		Title: ptr("Title"), Body: ptr("Body"), ContentHash: ptr("hash-" + id), Priority: 1, NextAttemptAt: now,
	}
}

func insert(t *testing.T, s *store.Store, items ...rows.Item) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, item := range items {
			inserted, err := newsdb.Insert(ctx, tx, item)
			if err != nil || !inserted {
				t.Fatalf("insert %s: %v %v", item.ItemID, inserted, err)
			}
		}
		return nil
	})
}

func get(t *testing.T, s *store.Store, id string) rows.Item {
	t.Helper()
	item, err := newsdb.Get(testkit.Context(t), s, id)
	must(t, err)
	if item == nil {
		t.Fatalf("no item %s", id)
	}
	return *item
}

func session(t *testing.T, s *store.Store, id string) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
		VALUES ($1, 'OPEN', $2, $2, '{}', 'm', 'p')`, id, now)
}

func reading(t *testing.T, s *store.Store, itemID string) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
		VALUES ('EVT-1', 'x', 'OPEN', 'LIVE', false, 'LOW', $1, $1) ON CONFLICT DO NOTHING`, now)
	exec(t, s, `INSERT INTO tank.event_items (reading_id, event_id, item_id, link, created_at)
		VALUES ('OBS-' || $1, 'EVT-1', $1, 'ORIGIN', $2)`, itemID, now)
}

var allStatuses = []rows.ItemStatus{
	rows.ItemBaseline, rows.ItemEvidence, rows.ItemNew, rows.ItemDuplicate, rows.ItemFilteredOut, rows.ItemWithAgent,
	rows.ItemDone, rows.ItemFailed, rows.ItemExpired,
}

func inStatus(id string, status rows.ItemStatus) rows.Item {
	item := news(id)
	item.Status = status
	item.Relevance = ptr(0.9)
	item.Attempts = 3
	item.Outcome = ptr("old")
	item.SessionID = ptr("SES-1")
	item.Route = &rows.Route{Decision: "ADDED", EventID: "EVT-1", Reanalysis: 1}
	item.Meta = record.Record{"a": "b"}
	if status == rows.ItemDuplicate {
		item.DuplicateOf = ptr("original")
	}
	return item
}

func later(d time.Duration) time.Time { return now.Add(d) }
