//go:build integration

package read

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const lookups = "testdata/golden/lookups.jsonl.gz"

func TestParity_lookups(t *testing.T) {
	golden.Run(t, lookups, map[string]func(golden.Case) (any, error){
		"open_events": given(func(args []any) (any, error) {
			s := testkit.Postgres(t)
			for i, row := range asRecords(args[0]) {
				if !onlyFailedSessions(row) {
					putListed(t, s, i, row)
				}
			}
			return call(t, s, tools(t, noMarket{}), "list_open_events", args[1].(record.Record))
		}),
		"token_facts": given(func(args []any) (any, error) { return tokenFacts(t, args) }),
		"event": func(c golden.Case) (any, error) {
			var recorded struct{ Stored json.RawMessage }
			if err := json.Unmarshal(c.Out, &recorded); err != nil {
				return nil, err
			}
			stored, err := golden.Decode(recorded.Stored)
			if err != nil {
				return nil, err
			}
			return record.Record{"stored": stored, "shown": object(t, shownEvent(t, string(recorded.Stored)))}, nil
		},
	}, golden.CompareOptions{Ignore: []string{
		"event_key", "class",
		"capture_chains", "shown.ems_assessments", "shown.beneficiary_maps", "shown.beneficiary_edges",
		"shown.event.first_card_deadline",
	}})
}

func onlyFailedSessions(row record.Record) bool {
	sessions := record.List(row, "sessions")
	return len(sessions) > 0 && !slices.ContainsFunc(sessions, func(value any) bool {
		return text(value.([]any)[0]) != string(rows.SessionFailed)
	})
}

func putListed(t *testing.T, s *store.Store, number int, row record.Record) {
	t.Helper()
	known := instant(t, row["known_to_us_at"])
	e := event(record.Str(row, "event_id"), known)
	e.Statement, e.TokenIDs = record.Str(row, "statement"), append([]string{}, record.Strings(row, "tokens_mentioned")...)
	for _, entity := range asRecords(row["entities"]) {
		e.Entities = append(e.Entities, rows.Entity{EntityID: record.Str(entity, "entity_id"), Role: record.Str(entity, "role")})
	}
	e.StageVerified, e.Freshness = true, record.StrPtr(row, "freshness")
	e.Lifecycle = rows.Lifecycle(record.Str(row, "lifecycle"))
	if row["public_at"] != nil {
		e.PublicAt = ptr(instant(t, row["public_at"]))
	}
	addEvents(t, s, e)
	for i, value := range record.List(row, "sessions") {
		pair := value.([]any)
		id := fmt.Sprintf("SES-%03d-%d", number, i)
		addSession(t, s, id, &e.EventID, rows.SessionStatus(text(pair[0])), testkit.Now())
		if pair[1] != nil {
			addInput(t, s, id, "item:ITM-1", instant(t, pair[1]))
		}
	}
	if asked := row["review_requested_at"]; asked != nil {
		fired := instant(t, asked)
		review(t, s, e.EventID, fired)
	}
}

func review(t *testing.T, s *store.Store, eventID string, fired time.Time) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: "WCH-" + eventID, EventID: eventID, Kind: rows.WatchReview, Origin: eventdom.OriginAnalyst,
			Text: "Look again", DueAt: &fired, ExpiresAt: fired.Add(time.Hour), Status: rows.WatchFired, FiredAt: &fired,
			CreatedAt: fired.Add(-time.Hour),
		})
	})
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
		pair := value.([]any)
		e := event(text(pair[0]), testkit.Now().Add(time.Duration(i)*time.Minute))
		other := record.Record{"token_id": "other:TOKEN", "capture_score": json.Number("1")}
		e.Class, e.Assessment = ptr(rows.ClassLow), &rows.Assessment{
			CaptureChains: []record.Record{other, pair[1].(record.Record)}, AssessedAt: "2026-12-24T00:00:00Z",
		}
		addEvents(t, s, e)
	}
	for i, value := range args[3].([]any) {
		row := value.([]any)
		addTicker(t, ch, text(row[0]), token, marketdata.RestSource("/ticker", false), instant(t, row[3]),
			text(row[1]), text(row[2]), uint64(i)+1)
	}
	return call(t, s, tools(t, ch), "get_token_facts", record.Record{"token_id": token})
}

func shownEvent(t *testing.T, stored string) string {
	t.Helper()
	documents := object(t, stored)
	counts := map[string]int{}
	for _, row := range asRecords(documents["claims"]) {
		reading := record.Str(row, "obs_id")
		counts[reading]++
		stored = strings.ReplaceAll(stored, record.Str(row, "claim_id"), eventdom.FactID(reading, counts[reading]))
	}
	documents = object(t, stored)
	s := testkit.Postgres(t)
	addSession(t, s, session, nil, rows.SessionOpen, testkit.Now())
	for _, source := range []string{"S01", "WEB"} {
		id := itemID
		if source == "WEB" {
			id = "web-" + strings.Repeat("1", 32)
		}
		addItem(t, s, rows.Item{
			ItemID: id, SourceID: source, Title: ptr("Document of " + source), URL: ptr("https://example.org/" + source),
			Body: ptr("The protocol launches."),
		})
	}
	e, readings := eventOf(t, documents)
	addEvents(t, s, e)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, reading := range readings {
			if err := eventsdb.AddReading(ctx, tx, reading); err != nil {
				return err
			}
		}
		return nil
	})
	return dispatch(t, dispatcher(t, s, noMarket{}), "get_event", "read", `{"event_id":"`+e.EventID+`"}`).Text
}

func eventOf(t *testing.T, documents record.Record) (rows.Event, []rows.Reading) {
	t.Helper()
	row := record.Map(documents, "event")
	e := event(record.Str(row, "event_id"), instant(t, row["known_to_us_at"]))
	e.Statement, e.Stage = record.Str(row, "statement"), record.Str(row, "event_state")
	e.StageVerified, _ = record.Bool(row, "state_verified")
	e.Certainty, e.CertaintyReason = record.Str(row, "certainty"), record.StrPtr(row, "certainty_reason")
	e.Freshness, e.NegativeMarker = record.StrPtr(row, "freshness"), record.StrPtr(row, "negative_marker")
	e.EventTime, e.PublicAt = ptr(instant(t, record.Path(row, "event_time", "value"))), ptr(instant(t, row["public_at"]))
	for _, entity := range asRecords(row["entities"]) {
		e.Entities = append(e.Entities, rows.Entity{EntityID: record.Str(entity, "entity_id"), Role: record.Str(entity, "role")})
	}
	assess(&e, documents)
	e = eventdom.WithTokens(e, record.Strings(row, "tokens_mentioned"))
	changes := map[string]string{}
	for _, change := range asRecords(documents["state_changes"]) {
		for _, id := range record.Strings(change, "evidence") {
			reading, _, _ := eventdom.ParseFactID(id)
			changes[reading] = record.Str(change, "to_state")
		}
	}
	var readings []rows.Reading
	for _, observation := range asRecords(documents["event_observations"]) {
		reading := rows.Reading{
			ReadingID: record.Str(observation, "obs_id"), EventID: e.EventID, ItemID: record.Str(observation, "item_id"),
			Link: rows.EvidenceLink(record.Str(observation, "link_type")), PublicAt: ptr(instant(t, observation["public_at"])),
			PublicBasis: record.StrPtr(row, "public_at_basis"), Freshness: record.StrPtr(observation, "freshness"),
			CreatedAt: testkit.Now(),
		}
		if stage := changes[reading.ReadingID]; stage != "" {
			reading.StageAfter = &stage
		}
		for _, claim := range asRecords(documents["claims"]) {
			if record.Str(claim, "obs_id") == reading.ReadingID {
				reading.Facts = append(reading.Facts, factOf(t, claim))
			}
		}
		readings = append(readings, reading)
	}
	return e, readings
}

func assess(e *rows.Event, documents record.Record) {
	for _, row := range asRecords(documents["ems_assessments"]) {
		class := rows.EventClass(record.Str(row, "class"))
		e.Class, e.MajorAt = &class, ptr(testkit.Now())
		e.Assessment = &rows.Assessment{
			Dims: record.Map(row, "dims"), ClassReasons: record.Strings(row, "class_reasons"),
			Horizon: record.Map(row, "impact_horizon"), AssessedAt: record.Str(row, "cutoff"),
			CaptureChains: asRecords(documents["capture_chains"]),
		}
	}
	for _, row := range asRecords(documents["beneficiary_maps"]) {
		e.Beneficiaries = &rows.Beneficiaries{
			MappedAt: record.Str(row, "cutoff"), AnalysisSet: record.Strings(row, "analysis_set"),
			NoCredibleSecondaryReason: record.StrPtr(row, "no_credible_secondary_reason"), Layers: map[string]rows.Layer{},
		}
		for name := range record.Map(row, "layers") {
			layer := record.Map(record.Map(row, "layers"), name)
			e.Beneficiaries.Layers[name] = rows.Layer{
				Status: record.Str(layer, "status"), Edges: record.Strings(layer, "edges"), Note: record.StrPtr(layer, "note"),
			}
		}
		gone := record.Record{"edge_id": "EDG-GONE", "token_id": "aave:AAVE", "current": false}
		e.Beneficiaries.Edges = []record.Record{gone}
		for _, edge := range asRecords(documents["beneficiary_edges"]) {
			edge["current"] = true
			e.Beneficiaries.Edges = append(e.Beneficiaries.Edges, edge)
		}
	}
}

func factOf(t *testing.T, claim record.Record) rows.Fact {
	t.Helper()
	var fact rows.Fact
	must(t, json.Unmarshal([]byte(canonical(t, claim)), &fact))
	fact.ID = cmp.Or(record.Str(claim, "claim_id"), fact.ID)
	return fact
}
