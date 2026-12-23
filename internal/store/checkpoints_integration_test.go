//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type recorder struct {
	store.DB
	statements []statement
}

type statement struct {
	sql  string
	args []any
}

func (r *recorder) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	r.statements = append(r.statements, statement{sql, args})
	return r.DB.Query(ctx, sql, args...)
}

func TestPort_metadata_pages_omit_large_document_payload(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	for n := range 5 {
		put(t, s, model.ReactionCheckpoints, fmt.Sprintf("pack%d", n), record.Record{
			"event_id": "pack", "token_id": "test:T", "revision": n + 1,
			"market_truth": record.Record{"large_payload": strings.Repeat("x", 10000)},
		}, store.Immutable())
	}
	rows := collect(t, s.Metadata(ctx, model.ReactionCheckpoints, []string{"event_id", "token_id", "revision", "missing"}, store.Filter{"event_id": "pack"}, 2))
	if len(rows) != 5 {
		t.Fatalf("%d rows", len(rows))
	}
	for n, row := range rows {
		same(t, row, record.Record{"event_id": "pack", "token_id": "test:T", "revision": n + 1, "missing": nil})
	}
}

func TestPort_metadata_reads_and_filters_keep_the_market_truth_payload(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	truth := record.Record{"mta_id": "lean", "large_payload": strings.Repeat("y", 5000)}
	for n, token := range []string{"test:A", "test:A", "test:B"} {
		put(t, s, model.ReactionCheckpoints, fmt.Sprintf("lean:%d", n), record.Record{
			"event_id": "lean", "token_id": token, "revision": n + 1, "market_truth": truth,
		}, store.Immutable())
	}
	filter := store.Filter{"event_id": "lean", "token_id": "test:A"}
	listed, err := s.List(ctx, model.ReactionCheckpoints, filter, 1000)
	must(t, err)
	for _, rows := range [][]record.Record{
		listed, collect(t, s.Metadata(ctx, model.ReactionCheckpoints, []string{"revision", "market_truth"}, filter, 1000)),
	} {
		same(t, column(rows, "revision"), []string{"1", "2"})
		for _, row := range rows {
			same(t, row["market_truth"], truth)
		}
	}
	byTruth, err := s.List(ctx, model.ReactionCheckpoints, store.Filter{"event_id": "lean", "market_truth": truth}, 1000)
	must(t, err)
	if len(byTruth) != 3 {
		t.Fatalf("%d rows", len(byTruth))
	}
}

func TestPort_reaction_checkpoint_metadata_pages_do_not_detoast_market_truth(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	for n := range 12 {
		blob := one[string](t, s, "SELECT string_agg(md5(random()::text), '') FROM generate_series(1,12500)")
		put(t, s, model.ReactionCheckpoints, fmt.Sprintf("e:%d", n), record.Record{
			"event_id": "e", "token_id": fmt.Sprintf("test:T%d", n%3), "checkpoint": "POST_1H", "revision": n + 1,
			"captured_at": "2026-10-28T10:00:00Z", "window_end": "2026-10-28T09:00:00Z",
			"anchor": record.Record{"ts": "2026-10-28T08:00:00Z"}, "market_truth": record.Record{"mta_id": "m", "blob": blob},
		}, store.Immutable())
	}
	fields := []string{"event_id", "token_id", "anchor", "checkpoint", "revision", "captured_at", "window_end"}
	seen := &recorder{DB: s}
	for _, filter := range []store.Filter{nil, {"event_id": "e"}, {"event_id": "e", "token_id": "test:T1"}} {
		rows := collect(t, store.MetadataOn(ctx, seen, model.ReactionCheckpoints, fields, filter, 1000))
		same(t, rows[0]["anchor"], record.Record{"ts": "2026-10-28T08:00:00Z"})
	}
	if len(seen.statements) != 3 {
		t.Fatalf("%d statements", len(seen.statements))
	}
	for _, page := range seen.statements {
		var plans []struct{ Plan plan }
		must(t, json.Unmarshal(one[[]byte](t, s, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+page.sql, page.args...), &plans))
		if blocks := plans[0].Plan.blocks(); blocks >= 40 {
			t.Errorf("%d shared blocks for %s", blocks, page.sql)
		}
	}
}

type plan struct {
	Hit   int    `json:"Shared Hit Blocks"`
	Read  int    `json:"Shared Read Blocks"`
	Plans []plan `json:"Plans"`
}

func (p plan) blocks() int {
	total := p.Hit + p.Read
	for _, child := range p.Plans {
		total += child.blocks()
	}
	return total
}

func TestPort_every_filtered_checkpoint_read_tests_the_metadata_column(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	const c = model.ReactionCheckpoints
	put(t, s, c, "e", record.Record{
		"event_id": "e", "token_id": "test:T", "revision": 1, "captured_at": "2026-10-28T10:00:00Z", "market_truth": record.Record{"m": 1},
	}, store.Immutable())
	seen := &recorder{DB: s}
	filter := store.Filter{"event_id": "e", "token_id": "test:T"}
	end := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	listed, err := store.ListOn(ctx, seen, c, filter, 1000)
	must(t, err)
	before, found, err := store.LatestBeforeOn(ctx, seen, c, "captured_at", end, filter)
	must(t, err)
	if len(listed) != 1 || !found || record.PyStr(before["revision"]) != "1" ||
		len(collect(t, store.AllOn(ctx, seen, c, filter, 1000))) != 1 ||
		len(collect(t, store.MetadataOn(ctx, seen, c, []string{"revision"}, filter, 1000))) != 1 ||
		len(collect(t, store.RangeOn(ctx, seen, c, store.RangeQuery{TimeField: "captured_at", End: &end, Filter: filter}))) != 1 {
		t.Fatal("a read missed the checkpoint")
	}
	document := regexp.MustCompile(`\bdocument"? (->|@>)`)
	for _, read := range seen.statements {
		if document.MatchString(read.sql) || !strings.Contains(read.sql, `"metadata" ->`) {
			t.Errorf("reads the document: %s", read.sql)
		}
	}
	if len(seen.statements) != 5 {
		t.Fatalf("%d statements", len(seen.statements))
	}
}
