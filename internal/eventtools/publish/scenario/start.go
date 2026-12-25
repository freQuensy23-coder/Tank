package scenario

import (
	"context"
	_ "embed"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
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

func (w *World) Announce(news contracts.CardNews, changes record.Record) contracts.CardVerdict {
	w.T.Helper()
	w.ChangeEvent(changes)
	call := w.Call("report_event", record.Record{})
	call.EventID = Event
	var verdict contracts.CardVerdict
	w.InTx(func(ctx context.Context, tx store.Tx) (err error) {
		verdict, err = w.Cards.Announce(ctx, tx, call, news)
		return err
	})
	return verdict
}
