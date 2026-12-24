//go:build integration

package store_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestDocumentsInsideRowTypesKeepTheirNumbers(t *testing.T) {
	s := testkit.Postgres(t)
	entry := pydec.MustParse("101.50")
	assessment := &rows.Assessment{
		Dims:          record.Record{"a": record.Record{"level": float64(1), "count": json.Number("1")}},
		ClassReasons:  []string{"a\x00b\xed\xa0\x80"},
		Horizon:       record.Record{"at": at, "price": entry, "list": []any{2.0, 2}},
		CaptureChains: []record.Record{{"score": 0.5, "whole": float64(14400)}},
		AssessedAt:    "x",
		AddedTokenIDs: []string{},
	}
	exec(t, s, addEvent, at)
	exec(t, s, "UPDATE tank.events SET assessment = $1", assessment)
	const want = `{"dims": {"a": {"count": 1, "level": 1.0}}, "horizon": {"at": "2020-02-29T23:59:59.123456Z", "list": [2.0, 2], "price": "101.50"}, ` +
		`"assessed_at": "x", "class_reasons": ["ab"], "capture_chains": [{"score": 0.5, "whole": 14400.0}], "added_token_ids": [], "magnitude_basis": null}`
	if got := one[string](t, s, "SELECT assessment::text FROM tank.events", nil); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	read := one[rows.Event](t, s, "SELECT * FROM tank.events", nil).Assessment
	if !reflect.DeepEqual(read.Dims, record.Record{"a": record.Record{"level": float64(1), "count": json.Number("1")}}) {
		t.Errorf("dims %#v", read.Dims)
	}
	if !reflect.DeepEqual(read.Horizon["list"], []any{float64(2), json.Number("2")}) || read.CaptureChains[0]["whole"] != float64(14400) {
		t.Errorf("%#v %#v", read.Horizon, read.CaptureChains)
	}
	lists := one[[]record.Record](t, s, `SELECT '[{"a":[1.0,1]}]'::jsonb`, nil)
	if !reflect.DeepEqual(lists, []record.Record{{"a": []any{float64(1), json.Number("1")}}}) {
		t.Errorf("%#v", lists)
	}
}

func TestADocumentIsCleanedOnlyForJSONB(t *testing.T) {
	s := testkit.Postgres(t)
	document := record.Record{"k\x00": []any{"a\x00", "b\xed\xa0\x80", "€😀"}}
	exec(t, s, "INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S', 'f', $1)", document)
	if got := one[string](t, s, "SELECT cursor::text FROM tank.feeds", nil); got != `{"k": ["a", "b", "€😀"]}` {
		t.Fatal(got)
	}
	exec(t, s, addEvent, at)
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('SE', 'EVT-1', 'OPEN', now(), now(), '{}', 'm', 'p')`)
	exec(t, s, "INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('SE', 'INPUT', 'item:I', $1)", document)
	raw := one[json.RawMessage](t, s, "SELECT content FROM tank.agent_messages", nil)
	back, err := record.DecodeRecord(raw)
	must(t, err)
	if !reflect.DeepEqual(back, document) {
		t.Fatalf("%#v", back)
	}
}
