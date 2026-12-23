//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestPort_append_only_and_immutable(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	put(t, s, model.Events, "e", record.Record{"event_id": "e"})
	alert := complete(model.Alerts, record.Record{"alert_id": "a", "version": 1, "event_id": "e", "card_text": "original"})
	first, err := s.Put(ctx, model.Alerts, "a:1", alert)
	must(t, err)
	same(t, first, alert)
	again, err := s.Put(ctx, model.Alerts, "a:1", alert)
	must(t, err)
	same(t, again, alert)
	changed := maps.Clone(alert)
	changed["card_text"] = "changed"
	_, err = s.Put(ctx, model.Alerts, "a:1", changed)
	refused(t, err, "ImmutableRecordError", "Immutable record: out.alerts/a:1")
	if !fault.IsRefusal(err) {
		t.Fatal("an immutable record error is not a refusal")
	}
	refused(t, s.Delete(ctx, model.Alerts, "a:1"), "ImmutableRecordError", "out.alerts/a:1")

	put(t, s, model.Tokens, "sealed", record.Record{"token_id": "sealed"}, store.Immutable())
	refused(t, s.Delete(ctx, model.Tokens, "sealed"), "ImmutableRecordError", "reg.tokens/sealed")
	_, err = s.Put(ctx, model.Tokens, "sealed", record.Record{"token_id": "sealed", "symbol": "X"})
	refused(t, err, "ImmutableRecordError", "reg.tokens/sealed")

	put(t, s, model.Tokens, "later", record.Record{"token_id": "later"})
	_, err = s.Put(ctx, model.Tokens, "later", record.Record{"token_id": "other"}, store.Immutable())
	refused(t, err, "ImmutableRecordError", "reg.tokens/later")
	put(t, s, model.Tokens, "later", record.Record{"token_id": "later"}, store.Immutable())
	if !one[bool](t, s, "SELECT immutable FROM reg.tokens WHERE storage_key='later'") {
		t.Fatal("an equal immutable write did not seal the record")
	}
}

func TestMissingRecords(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	_, err := s.Get(ctx, model.Tokens, "absent")
	refused(t, err, fault.KeyError, "absent")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	must(t, s.Delete(ctx, model.Tokens, "absent"))
	_, err = s.Get(ctx, "no.table", "x")
	refused(t, err, fault.ValueError, "Unknown collection: no.table")
	_, err = s.Get(ctx, model.FlowBars, "x")
	refused(t, err, fault.RuntimeError, "mkt.flow_bars_1m is stored in ClickHouse only; TANK_CLICKHOUSE_URL is not set")
}

func TestDocumentsAreIsolatedFromTheirCallersAndKeepExactNumbers(t *testing.T) {
	s := testkit.Postgres(t)
	doc := record.Record{
		"token_id": "a", "text": "ключ \u2028 <&> 🙂", "nested": record.Record{"list": []any{1, "x"}},
		"big": json.Number("123456789012345678901234567890"), "float": 0.1, "whole": 5.0, "null": nil,
	}
	stored := put(t, s, model.Tokens, "a", doc)
	record.Map(stored, "nested")["list"] = "broken"
	record.Map(doc, "nested")["list"] = "broken"
	read := get(t, s, model.Tokens, "a")
	want := `{"big":123456789012345678901234567890,"float":0.1,"nested":{"list":[1,"x"]},"null":null,"text":"ключ ` + "\u2028" + ` <&> 🙂","token_id":"a","whole":5.0}`
	text, err := record.Canonical(read)
	must(t, err)
	if text != want {
		t.Fatalf("got  %s\nwant %s", text, want)
	}
}

func TestEveryProjectedColumnIsWritten(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, `DO $$ DECLARE r record; BEGIN
		FOR r IN SELECT conrelid::regclass AS relation, conname FROM pg_constraint c JOIN pg_class k ON k.oid=c.conrelid
			WHERE c.contype IN ('c','f') AND (SELECT nspname FROM pg_namespace n WHERE n.oid=k.relnamespace) IN ('reg','ingest','evt','ana','out','ops','scout','qa')
			ORDER BY c.contype DESC
		LOOP EXECUTE format('ALTER TABLE %s DROP CONSTRAINT IF EXISTS %I CASCADE', r.relation, r.conname); END LOOP;
	END $$`)
	exec(t, s, "ALTER TABLE ops.jobs DISABLE TRIGGER job_lifecycle")
	exec(t, s, "SET timezone='UTC'")
	checked := 0
	for _, spec := range model.All() {
		c := spec.Name
		if spec.ClickHouse || strings.HasPrefix(string(c), "mkt.") {
			continue
		}
		t.Run(string(c), func(t *testing.T) {
			doc := record.Record{}
			for i, field := range spec.Columns {
				doc[field.Name] = sample(field, i)
			}
			for _, precision := range spec.Precision {
				doc[precision] = "EXACT"
				delete(doc, precision+"_reason")
			}
			delete(doc, "published_at_bucket_size_s")
			stored, err := s.Put(testkit.Context(t), c, "key", doc)
			must(t, err)
			same(t, get(t, s, c, "key"), stored)
			row := object(t, s, "SELECT to_jsonb(t) FROM "+quoted(c)+" t WHERE storage_key='key'")
			for _, field := range spec.Columns {
				want := doc[field.Name]
				if field.Type == model.Timestamptz {
					want = "2026-12-24T01:02:03.456789+00:00"
				}
				left, right := record.PyStr(row[field.Name]), record.PyStr(want)
				if field.Type == model.JSONB || field.Type == model.TextArray {
					same(t, row[field.Name], want)
				} else if left != right {
					t.Errorf("%s (%v) is %s, want %s", field.Name, field.Type, left, right)
				}
			}
			checked++
		})
	}
	if checked < 38 {
		t.Fatalf("checked %d collections", checked)
	}
}

func quoted(c model.Collection) string {
	schema, table, _ := strings.Cut(string(c), ".")
	return `"` + schema + `"."` + table + `"`
}

func sample(field model.Column, i int) any {
	switch field.Type {
	case model.Text:
		return fmt.Sprintf("%s-%d", field.Name, i)
	case model.Char:
		if strings.HasSuffix(field.Name, "_grade") {
			return "A"
		}
		return strings.Repeat(string(rune('a'+i%6)), 64)
	case model.Bool:
		return i%2 == 0
	case model.Timestamptz:
		return "2026-12-24T01:02:03.456789Z"
	case model.JSONB:
		return record.Record{"n": json.Number("1"), "list": []any{"a", nil}}
	case model.TextArray:
		return []any{"a", "b \"c\"", ""}
	case model.Numeric:
		return "1.25"
	case model.Real:
		return json.Number("0.5")
	}
	return json.Number(fmt.Sprint(i + 1))
}

func TestPort_postgres_nested_temporal_projection(t *testing.T) {
	s := testkit.Postgres(t)
	at := iso(now())
	doc := put(t, s, model.Events, "e", record.Record{
		"event_id": "e", "event_time": record.Record{"value": at, "precision": "EXACT", "quote": "evidence"},
	})
	same(t, get(t, s, model.Events, "e"), doc)
	row := object(t, s, "SELECT jsonb_build_object('p', event_time_prec, 'same', event_time=$1) FROM evt.events", at)
	same(t, row, record.Record{"p": "EXACT", "same": true})
}

func TestPort_decision_structured_condition_projection(t *testing.T) {
	s := testkit.Postgres(t)
	put(t, s, model.Events, "e", record.Record{"event_id": "e"})
	put(t, s, model.MarketTruth, "m", record.Record{"mta_id": "m", "event_id": "e"})
	conditions := []any{record.Record{"cond_id": "cond-a", "role": "UPGRADE", "expr": record.Record{"metric": "dc.class", "value": "HIGH"}}}
	put(t, s, model.Decisions, "d", record.Record{
		"dec_id": "d", "event_id": "e", "mta_id": "m", "conditions": conditions, "trade_reasons": []any{"DATA_LOW"},
	})
	same(t, get(t, s, model.Decisions, "d")["conditions"], conditions)
	row := object(t, s, "SELECT jsonb_build_object('c', conditions, 'r', trade_reasons) FROM ana.decisions")
	same(t, row, record.Record{"c": []any{"cond-a"}, "r": []any{"DATA_LOW"}})
}

func TestPort_sql_typed_completeness_and_serials(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	_, err := s.Exec(ctx, "INSERT INTO evt.events(storage_key,document,event_id) VALUES ('e','{}','e')")
	refused(t, err, "CheckViolation", "")
	_, err = s.Put(ctx, model.Events, "e", record.Record{"event_id": "e"})
	refused(t, err, "CheckViolation", "")
	put(t, s, model.Events, "e", record.Record{"event_id": "e"})
	for _, key := range []string{"s1", "s2"} {
		put(t, s, model.StateChanges, key, record.Record{
			"event_id": "e", "ladder": "EVENT", "to_state": "RUMOR", "evidence": []any{}, "changed_at": iso(now()),
		}, store.Immutable())
	}
	if n := one[int64](t, s, "SELECT count(DISTINCT id) FROM evt.state_changes WHERE id > 0"); n != 2 {
		t.Fatalf("%d serial ids", n)
	}
}

func TestListFiltersUseTheTypedColumns(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	at := iso(now())
	for n := range 3 {
		put(t, s, model.Events, fmt.Sprint(n), record.Record{
			"event_id": fmt.Sprint(n), "state_verified": n == 1, "known_to_us_at": at, "theme_tags": []any{"a"}, "nested": record.Record{"n": n},
		})
	}
	for _, check := range []struct {
		filter store.Filter
		want   int
	}{
		{store.Filter{"state_verified": true}, 1},
		{store.Filter{"known_to_us_at": at}, 3},
		{store.Filter{"theme_tags": []any{"a"}}, 3},
		{store.Filter{"theme_tags": []any{}}, 0},
		{store.Filter{"nested": record.Record{"n": 2}}, 1},
		{store.Filter{"nested": record.Record{}}, 0},
		{store.Filter{"event_id": "1", "lifecycle": "DETECTED"}, 1},
		{store.Filter{"lifecycle": "CLOSED"}, 0},
	} {
		listed, err := s.List(ctx, model.Events, check.filter, 1000)
		must(t, err)
		all := collect(t, s.All(ctx, model.Events, check.filter, 2))
		if len(listed) != check.want || len(all) != check.want {
			t.Errorf("%v listed %d and iterated %d, want %d", check.filter, len(listed), len(all), check.want)
		}
	}
	first, err := s.List(ctx, model.Events, nil, 2)
	must(t, err)
	if keys := column(first, "event_id"); len(keys) != 2 || keys[0] != "0" {
		t.Fatal(keys)
	}
	none, err := s.List(ctx, model.Events, nil, 0)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
	_, err = s.List(ctx, model.Events, nil, -1)
	refused(t, err, fault.ValueError, "limit must be nonnegative")
}

func TestTableColumnsNamesBaseTables(t *testing.T) {
	s := testkit.Postgres(t)
	columns, err := s.TableColumns(testkit.Context(t))
	must(t, err)
	if len(columns) < 40 || len(columns["evt.events"]) < 10 || columns["evt.events"][0] == "" {
		t.Fatalf("%d tables, evt.events %v", len(columns), columns["evt.events"])
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return tx.Delete(ctx, model.Tokens, "absent")
	})
}
