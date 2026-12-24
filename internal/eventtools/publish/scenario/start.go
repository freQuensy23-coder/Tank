package scenario

import (
	_ "embed"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

//go:embed start.json
var start []byte

func Start(t *testing.T) record.Record {
	t.Helper()
	decoded, err := record.DecodeRecord(start)
	Must(t, err)
	return decoded
}

func Begin(t *testing.T) *World {
	t.Helper()
	w := New(t)
	w.Build(Start(t))
	w.Truth.Fresh = map[string]record.Record{Token: w.Truths()}
	return w
}

func (w *World) Truths() record.Record { return record.Map(list(Start(w.T), "truths")[0], "truth") }

func (w *World) OpenCall(openedAt time.Time) {
	w.AddCall(record.Record{
		"call_id": "CAL-1", "token_id": Token, "opened_at": openedAt.Format(time.RFC3339), "entry_ref_price": "10",
		"invalidation_price": "9",
	})
}

func (w *World) Decide() record.Record {
	w.T.Helper()
	return w.Accepted("get_decision", record.Record{"token_id": Token})
}

func Card(kind string) record.Record {
	return record.Record{
		"kind": kind, "what": "World opens access.", "verdict": "Access is approved",
		"why": []any{"Fees rise", "Users can join"},
	}
}

func (w *World) Publish(kind string) record.Record {
	w.T.Helper()
	return w.Accepted("publish_card", Card(kind))
}

func (w *World) Published(kind, reason string) {
	w.T.Helper()
	if shown := w.Publish(kind); shown["published"] != true || shown["reason"] != reason {
		w.T.Fatalf("%v, want %s", shown, reason)
	}
}

func (w *World) Withheld(kind, reason string) {
	w.T.Helper()
	before := w.Count("cards")
	if shown := w.Publish(kind); shown["published"] != false || shown["reason"] != reason || w.Count("cards") != before {
		w.T.Fatalf("%v, want %s", shown, reason)
	}
}
