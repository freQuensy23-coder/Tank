//go:build integration

package read

import (
	"context"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const lookups = "testdata/golden/lookups.jsonl.gz"

func TestParity_lookups(t *testing.T) {
	golden.Run(t, lookups, map[string]func(golden.Case) (any, error){
		"open_events": given(func(args []any) (any, error) {
			s := testkit.Postgres(t)
			for _, row := range asRecords(args[0]) {
				putListed(t, s, row)
			}
			return call(t, s, tools(t, noMarket{}), "list_open_events", args[1].(record.Record))
		}),
		"token_facts": given(func(args []any) (any, error) { return tokenFacts(t, args) }),
	}, golden.CompareOptions{})
}

func putListed(t *testing.T, s *store.Store, row record.Record) {
	t.Helper()
	e := event(record.Str(row, "event_id"), instant(t, row["known_to_us_at"]))
	e.Statement, e.TokenIDs = record.Str(row, "statement"), append([]string{}, record.Strings(row, "tokens")...)
	e.Lifecycle = rows.Lifecycle(record.Str(row, "lifecycle"))
	for _, entity := range asRecords(row["entities"]) {
		e.Entities = append(e.Entities, rows.Entity{EntityID: record.Str(entity, "entity_id"), Role: record.Str(entity, "role")})
	}
	addEvents(t, s, e)
	if row["given_at"] != nil {
		id := "SES-" + e.EventID
		addSession(t, s, id, e.EventID, rows.SessionOpen, testkit.Now())
		addInput(t, s, id, "item:ITM-1", instant(t, row["given_at"]))
	}
}

func tokenFacts(t *testing.T, args []any) (any, error) {
	t.Helper()
	s, ch, token := testkit.Postgres(t), testkit.ClickHouse(t), text(args[0])
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, row := range asRecords(args[1]) {
			payload := record.CloneRecord(row)
			for _, name := range []string{"kind", "chain", "ts", "reason", "available"} {
				delete(payload, name)
			}
			if err := capturedb.AddSupply(ctx, tx, rows.SupplyObs{
				TokenID: token, Kind: rows.SupplyKind(record.Str(row, "kind")), Chain: record.Str(row, "chain"),
				TS: instant(t, row["ts"]), Reason: record.StrPtr(row, "reason"), Payload: payload,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	for i, value := range args[2].([]any) {
		row := value.([]any)
		addTicker(t, ch, text(row[0]), token, marketdata.RestSource("/ticker", false), instant(t, row[3]),
			text(row[1]), text(row[2]), uint64(i)+1)
	}
	return call(t, s, tools(t, ch), "get_token_facts", record.Record{"token_id": token})
}
