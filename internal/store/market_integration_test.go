//go:build integration

package store_test

import (
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestMarketTablesRoundTrip(t *testing.T) {
	s := testkit.Postgres(t)
	const at = "2026-12-24T01:02:03.456Z"
	docs := map[model.Collection]record.Record{
		model.HotTokens:    {"token_id": "t", "event_id": "e", "priority": 2, "since": at, "since_prec": "EXACT"},
		model.BackfillRuns: {"backfill_id": "b", "status": "PENDING", "anchor": at, "result": record.Record{"instruments": []any{}}},
		model.CaptureRequests: {
			"request_id": "r", "kind": "BACKFILL", "status": "PENDING", "budget_s": "12.50", "requested_at": at, "request": record.Record{"x": nil},
		},
		model.CaptureGaps:    {"gap_id": "g", "instrument_id": "i", "kind": "TRADES", "start": at, "end": at, "status": "OPEN"},
		model.CaptureStreams: {"instrument_id": "i", "stream": "trades", "state": "LIVE", "watermark_ts": at, "detail": record.Record{"n": 1}, "recent_polls": []any{1}},
		model.SupplyObs: {
			"token_id": "t", "ts": at, "available": true, "transfer_queries_succeeded": 4, "flows": record.Record{"a": 1.5}, "inference_limits": []any{"a", "b"},
			"unsupported_venues": []any{},
		},
		model.Unlocks: {"token_id": "t", "date": at, "qty": "1.23400000000000000000000000001", "sale_inferred": false},
	}
	for c, doc := range docs {
		t.Run(string(c), func(t *testing.T) {
			spec, err := model.Spec(c)
			must(t, err)
			stored := put(t, s, c, "key", doc)
			read := get(t, s, c, "key")
			same(t, stored, read)
			if len(read) != len(spec.Columns) || len(record.Str(read, "semantic_fingerprint")) != 64 {
				t.Errorf("%d fields of %d, fingerprint %v", len(read), len(spec.Columns), read["semantic_fingerprint"])
			}
			for key, want := range doc {
				if want == at {
					want = "2026-12-24T01:02:03.456000Z"
				}
				same(t, record.Record{key: read[key]}, record.Record{key: want})
			}
			filter := store.Filter{}
			for key, value := range doc {
				filter[key] = value
			}
			listed, err := s.List(testkit.Context(t), c, filter, 10)
			must(t, err)
			if len(listed) != 1 {
				t.Errorf("the filter by its own fields found %d rows", len(listed))
			}
			must(t, s.Delete(testkit.Context(t), c, "key"))
			absent(t, s, c, "key")
		})
	}
}

func TestMarketWritesFollowTheIdentityAndTheMeaning(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	base := record.Record{"token_id": "t", "event_id": "e", "priority": 1, "since": "2026-12-24T00:00:00Z", "recorded_at": "2026-12-24T01:00:00Z"}
	put(t, s, model.HotTokens, "first", base)
	version := func() string { return one[string](t, s, "SELECT xmin::text FROM mkt.hot_tokens") }
	before := version()
	same(t, put(t, s, model.HotTokens, "first", merged(base, record.Record{"recorded_at": "2026-12-24T02:00:00Z", "code_version": "new"}))["recorded_at"],
		"2026-12-24T01:00:00Z")
	if version() != before {
		t.Fatal("a write with the same meaning changed the row")
	}
	put(t, s, model.HotTokens, "second", merged(base, record.Record{"priority": 2}))
	absent(t, s, model.HotTokens, "first")
	same(t, get(t, s, model.HotTokens, "second")["priority"], json.Number("2"))

	_, err := s.Put(ctx, model.HotTokens, "k", record.Record{"token_id": "t", "event_id": ""})
	refused(t, err, fault.ValueError, "Missing typed market identity mkt.hot_tokens: ('token_id', 'event_id')")
	_, err = s.Put(ctx, model.CaptureGaps, "k", record.Record{"status": "OPEN"})
	refused(t, err, fault.ValueError, "Missing typed market identity mkt.capture_gaps: ('gap_id',)")
	_, err = s.List(ctx, model.HotTokens, store.Filter{"nope": 1}, 1)
	refused(t, err, fault.ValueError, "Unknown typed market filter mkt.hot_tokens.nope")
	found, err := s.List(ctx, model.HotTokens, store.Filter{"expires_at": nil, "priority": 2}, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("%v %v", found, err)
	}
}
