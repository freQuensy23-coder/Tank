//go:build integration

package store_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestDocumentsInsideStructsKeepTheirNumbers(t *testing.T) {
	type report struct {
		Dims    record.Record   `json:"dims"`
		Reasons []string        `json:"reasons"`
		Horizon record.Record   `json:"horizon"`
		Chains  []record.Record `json:"chains"`
		Added   []string        `json:"added"`
		Basis   *string         `json:"basis"`
	}
	s := testkit.Postgres(t)
	written := &report{
		Dims:    record.Record{"a": record.Record{"level": float64(1), "count": json.Number("1")}},
		Reasons: []string{"a\x00b\xed\xa0\x80"},
		Horizon: record.Record{"at": at, "price": pydec.MustParse("101.50"), "list": []any{2.0, 2}},
		Chains:  []record.Record{{"score": 0.5, "whole": float64(14400)}},
		Added:   []string{},
	}
	exec(t, s, "INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S', 'f', $1)", written)
	const want = `{"dims": {"a": {"count": 1, "level": 1.0}}, "added": [], "basis": null, "chains": [{"score": 0.5, "whole": 14400.0}], ` +
		`"horizon": {"at": "2020-02-29T23:59:59.123456Z", "list": [2.0, 2], "price": "101.50"}, "reasons": ["ab"]}`
	if got := one[string](t, s, "SELECT cursor::text FROM tank.feeds", nil); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	read := one[struct{ Cursor report }](t, s, "SELECT cursor FROM tank.feeds", nil).Cursor
	if !reflect.DeepEqual(read.Dims, written.Dims) {
		t.Errorf("dims %#v", read.Dims)
	}
	if !reflect.DeepEqual(read.Horizon["list"], []any{float64(2), json.Number("2")}) || read.Chains[0]["whole"] != float64(14400) {
		t.Errorf("%#v %#v", read.Horizon, read.Chains)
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
