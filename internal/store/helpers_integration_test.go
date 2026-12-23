//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const probeSQL = `CREATE SCHEMA reg;
CREATE TABLE reg.tokens(storage_key text PRIMARY KEY, document jsonb NOT NULL);
INSERT INTO reg.tokens VALUES ('one','{"token_id":"one"}'),('two','{"token_id":"two"}')`

func now() time.Time { return clock.System{}.Now() }

func iso(at time.Time) string { return timeprec.ISO(at) }

func open(t *testing.T, url string, size int32) *store.Store {
	t.Helper()
	s, err := store.Open(testkit.Context(t), store.Config{URL: url, MaxConn: size})
	must(t, err)
	t.Cleanup(s.Close)
	return s
}

func probe(t *testing.T, size int32) *store.Store {
	t.Helper()
	s := open(t, testkit.EmptyPostgresURL(t), size)
	_, err := s.Pool().Exec(testkit.Context(t), probeSQL)
	must(t, err)
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	left, err := record.Canonical(got)
	must(t, err)
	right, err := record.Canonical(want)
	must(t, err)
	if left != right {
		t.Fatalf("got  %s\nwant %s", left, right)
	}
}

func refused(t *testing.T, err error, kind fault.Kind, text string) {
	t.Helper()
	var kinded fault.Kinded
	if !errors.As(err, &kinded) || kinded.ErrorKind() != string(kind) || !strings.Contains(err.Error(), text) {
		t.Fatalf("got error %v, want %s with %q", err, kind, text)
	}
}

func exec(t *testing.T, db store.DB, sql string, args ...any) {
	t.Helper()
	_, err := db.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func one[T any](t *testing.T, db store.DB, sql string, args ...any) T {
	t.Helper()
	found, err := db.Query(testkit.Context(t), sql, args...)
	must(t, err)
	value, err := pgx.CollectExactlyOneRow(found, pgx.RowTo[T])
	must(t, err)
	return value
}

func object(t *testing.T, db store.DB, sql string, args ...any) record.Record {
	t.Helper()
	doc, err := record.DecodeRecord(one[[]byte](t, db, sql, args...))
	must(t, err)
	return doc
}

func put(t *testing.T, db store.DB, c model.Collection, key string, doc record.Record, opts ...store.PutOption) record.Record {
	t.Helper()
	stored, err := db.Put(testkit.Context(t), c, key, complete(c, doc), opts...)
	must(t, err)
	return stored
}

func get(t *testing.T, db store.DB, c model.Collection, key string) record.Record {
	t.Helper()
	doc, err := db.Get(testkit.Context(t), c, key)
	must(t, err)
	return doc
}

func absent(t *testing.T, db store.DB, c model.Collection, key string) {
	t.Helper()
	_, found, err := db.Find(testkit.Context(t), c, key)
	must(t, err)
	if found {
		t.Fatalf("%s/%s exists", c, key)
	}
}

func collect(t *testing.T, all iter.Seq2[record.Record, error]) []record.Record {
	t.Helper()
	docs, err := gather(all)
	must(t, err)
	return docs
}

func gather(all iter.Seq2[record.Record, error]) ([]record.Record, error) {
	var docs []record.Record
	for doc, err := range all {
		if err != nil {
			return docs, err
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func column(docs []record.Record, key string) []string {
	values := make([]string, len(docs))
	for i, doc := range docs {
		values[i] = record.PyStr(doc[key])
	}
	return values
}

func idle(t *testing.T, s *store.Store) {
	t.Helper()
	if stat := s.Pool().Stat(); stat.AcquiredConns() != 0 {
		t.Fatalf("%d connections are still acquired", stat.AcquiredConns())
	}
}

func inTx(t *testing.T, db store.DB, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, db.InTx(testkit.Context(t), fn))
}

func complete(c model.Collection, doc record.Record) record.Record {
	at := iso(now())
	common := record.Record{
		"config_version": "test-config", "code_version": "test-code",
		"model_id": "test-model", "prompt_version": "test-prompt",
	}
	var defaults record.Record
	switch c {
	case model.SourceItems:
		defaults = record.Record{
			"feed": "test:fixture", "external_id": doc["item_id"], "published_prec": "COLLECTION_ONLY",
			"observed_at": at, "raw_ref": "/test/raw", "raw_sha256": strings.Repeat("a", 64),
			"content_hash": strings.Repeat("b", 64), "source_class": "PRIMARY",
			"relevance": record.Record{"decision": "ALWAYS"}, "extraction_status": "PENDING", "source_id": "TEST",
		}
	case model.Events:
		defaults = record.Record{
			"statement": "Synthetic storage fixture.", "theme_tags": []any{}, "public_at": at,
			"public_at_precision": "EXACT", "public_at_basis": "SYNTHETIC_FIXTURE", "known_to_us_at": at,
			"freshness": "FRESH", "event_state": "RUMOR", "state_verified": false, "certainty": "HIGH",
			"timing_confidence": "HIGH", "best_source_class": "PRIMARY", "lifecycle": "DETECTED",
		}
	case model.Assessments:
		defaults = merged(common, record.Record{
			"version": json.Number("1"), "cutoff": at, "dims": record.Record{}, "class_reasons": []any{},
			"impact_horizon": record.Record{}, "class": "LOW",
		})
	case model.MarketTruth:
		defaults = merged(common, record.Record{
			"token_id": "test:T", "cutoff": at, "primary_window": "W1H", "move_class": "UNKNOWN",
			"alternatives": []any{}, "divergence": record.Record{}, "flags": []any{}, "decisive_facts": []any{},
			"data_confidence": record.Record{"class": "LOW"}, "class_confidence": "LOW", "detail": record.Record{},
		})
	case model.Decisions:
		defaults = record.Record{
			"token_id": "test:T", "cutoff": at, "thesis_grade": "D", "thesis_rule": "D", "trade_grade": "D",
			"trade_reasons": []any{"TRADE_BASE_D"}, "action": "WAIT", "action_rule": "A1", "tactical": false,
			"investigate": false, "outlook": record.Record{}, "conditions": []any{},
		}
	case model.Alerts:
		defaults = merged(common, record.Record{
			"kind": "FULL", "generated_at": at, "card_text": "Synthetic storage card.", "card_struct": record.Record{},
			"decisions": []any{}, "evidence_bundle_id": strings.Repeat("a", 64),
		})
	case model.OpsNotices:
		defaults = record.Record{"text": "Synthetic notice.", "created_at": at, "created_by": "scheduler"}
	}
	return merged(defaults, doc)
}

func merged(base, over record.Record) record.Record {
	result := maps.Clone(base)
	if result == nil {
		result = record.Record{}
	}
	maps.Copy(result, over)
	return result
}
