//go:build integration

package read

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const resultLimit = 40_000

func read(t *testing.T, s *store.Store, set *Set, tool string, args record.Record) record.Record {
	t.Helper()
	value, err := call(t, s, set, tool, args)
	must(t, err)
	return value.(record.Record)
}

func ids(list any, key string) []string {
	found := []string{}
	for _, row := range asRecords(list) {
		found = append(found, record.Str(row, key))
	}
	return found
}

func expect(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestAnItemIsReadWithItsSource(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	addItem(t, s, rows.Item{ItemID: itemID, SourceID: "S15", Title: ptr("Title"), Body: ptr("Whole text")})
	got := read(t, s, set, "get_item", record.Record{"item_id": itemID})
	if got["text"] != "Whole text" || got["source_id"] != "S15" || record.Str(got, "source_name") == "" ||
		record.Str(got, "source_class") == "" {
		t.Fatal(got)
	}
}

func TestPort_missing_records_are_named(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	for tool, given := range map[string]struct{ field, text string }{
		"get_item": {"item_id", "Missing ingest.source_items: X"}, "get_event": {"event_id", "Missing evt.events: X"},
	} {
		if _, err := call(t, s, set, tool, record.Record{given.field: "X"}); err == nil || err.Error() != given.text {
			t.Errorf("%s: %v", tool, err)
		}
	}
}

func TestSearchFindsTheNewestTwentyItemsOfItsPeriod(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	for n := range 25 {
		addItem(t, s, rows.Item{
			ItemID: fmt.Sprintf("ITM-%026d", n), SourceID: "S01", Title: ptr("Uniswap vote"), Body: ptr("Fees"),
			ObservedAt: testkit.Now().Add(-time.Duration(n) * time.Hour),
		})
	}
	addItem(t, s, rows.Item{ItemID: "old", SourceID: "S01", Body: ptr("Uniswap"), ObservedAt: testkit.Now().AddDate(0, 0, -91)})
	addItem(t, s, rows.Item{ItemID: "month", SourceID: "S15", Body: ptr("Uniswap"), ObservedAt: testkit.Now().AddDate(0, 0, -30)})
	addItem(t, s, rows.Item{ItemID: "other", SourceID: "S15", Body: ptr("Aave")})

	found := ids(read(t, s, set, "search_tank_items", record.Record{"query": "uniswap"})["items"], "item_id")
	if len(found) != 20 || found[0] != "ITM-"+strings.Repeat("0", 26) || slices.Contains(found, "month") {
		t.Fatal(found)
	}
	for name, given := range map[string]struct {
		args record.Record
		want []string
	}{
		"source":      {record.Record{"query": "uniswap", "source_ids": []any{"S15"}}, []string{"month"}},
		"days":        {record.Record{"query": "uniswap", "source_ids": []any{"S15"}, "days": json.Number("29")}, []string{}},
		"all words":   {record.Record{"query": "fees uniswap", "source_ids": []any{"S15"}}, []string{}},
		"empty query": {record.Record{"query": "", "source_ids": []any{"S15"}}, []string{"other", "month"}},
	} {
		expect(t, name, ids(read(t, s, set, "search_tank_items", given.args)["items"], "item_id"), given.want)
	}
	if _, err := call(t, s, set, "search_tank_items", record.Record{"query": "", "days": json.Number("91")}); err == nil {
		t.Error("91 days were accepted")
	}
}

func TestLongHitsAreAllShownWithinTheLimit(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, session, nil, rows.SessionOpen, testkit.Now())
	for n := range 20 {
		addItem(t, s, rows.Item{ItemID: fmt.Sprintf("ITM-%026d", n), SourceID: "S01", Body: ptr(strings.Repeat("vote € ", 2000))})
	}
	got := dispatch(t, dispatcher(t, s, noMarket{}), "search_tank_items", "one", `{"query":"vote","days":null,"source_ids":null}`)
	shown := object(t, got.Text)
	if got.Status != rows.ToolOK || len(asRecords(shown["items"])) != 20 || shown["_truncated"] != nil {
		t.Fatalf("%s: %d hits", got.Status, len(asRecords(shown["items"])))
	}
	whole := read(t, s, tools(t, noMarket{}), "search_tank_items", record.Record{"query": "vote"})
	if size := len(canonical(t, whole)); size > resultLimit || size < resultLimit*9/10 {
		t.Fatal(size)
	}
}

func TestPort_a_single_row_over_the_limit_still_advances_the_page(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, session, nil, rows.SessionOpen, testkit.Now())
	huge, small := event("EVT-HUGE", testkit.Now()), event("EVT-SMALL", testkit.Now().Add(-time.Minute))
	huge.Statement = strings.Repeat("x", 60_000)
	addEvents(t, s, huge, small)
	d := dispatcher(t, s, noMarket{})
	first := dispatch(t, d, "list_open_events", "one", `{}`)
	page := object(t, first.Text)
	next, _ := record.Int(page, "next_offset")
	if len(asRecords(page["events"])) != 1 || next != 1 || page["_truncated"] == nil || len(first.Text) > resultLimit {
		t.Fatal(first.Text[:300])
	}
	second := object(t, dispatch(t, d, "list_open_events", "two", `{"offset":1,"query":null}`).Text)
	if events := asRecords(second["events"]); len(events) != 1 || events[0]["statement"] != "News" || second["next_offset"] != nil {
		t.Fatal(second)
	}
}

func TestPort_pages_return_every_match_once_with_the_total(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	var events []rows.Event
	var want []string
	for n := range 123 {
		e := event(fmt.Sprintf("evt-%03d", n), testkit.Now().Add(-time.Duration(n)*time.Minute))
		e.TokenIDs = []string{"bitcoin:BTC"}
		events, want = append(events, e), append(want, e.EventID)
	}
	addEvents(t, s, events...)
	var seen []string
	var offset any
	pages := 0
	for {
		page := read(t, s, set, "list_open_events", record.Record{"token_id": "bitcoin:BTC", "offset": offset})
		seen, pages = append(seen, ids(page["events"], "event_id")...), pages+1
		if page["next_offset"] == nil {
			break
		}
		offset = json.Number(record.PyStr(page["next_offset"]))
	}
	expect(t, "events", seen, want)
	if pages != 3 {
		t.Fatal(pages)
	}
}

func TestOnlyNewsKeepsAnEventInTheListOfOpenEvents(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	now, known := testkit.Now(), testkit.Now().AddDate(0, 0, -9)
	given := map[string]string{"EVT-WATCHED": "watch:CND-1", "EVT-GIVEN": "item:ITM-1", "EVT-MERGED": "merge:EVT-0"}
	for eventID, key := range given {
		addEvents(t, s, event(eventID, known))
		addSession(t, s, "SES-"+eventID, &eventID, rows.SessionOpen, now)
		addInput(t, s, "SES-"+eventID, "item:ITM-0", known)
		addInput(t, s, "SES-"+eventID, key, now.Add(-time.Hour))
	}
	converted, alone := event("EVT-Z", known), "EVT-Z"
	converted.LastNewsAt = now.Add(-2 * time.Hour)
	addEvents(t, s, converted)
	addSession(t, s, "SES-Z", &alone, rows.SessionOpen, now)
	page := read(t, s, set, "list_open_events", record.Record{})
	expect(t, "events", ids(page["events"], "event_id"), []string{"EVT-GIVEN", "EVT-MERGED", "EVT-Z"})
	expect(t, "activity", ids(page["events"], "last_activity_at"),
		[]string{"2026-12-23T23:00:00Z", "2026-12-23T23:00:00Z", "2026-12-23T22:00:00Z"})
}

func TestAnOpenEventIsListedAlsoWhenItsSessionsFailed(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	now, failed := testkit.Now(), "EVT-FAILED"
	addEvents(t, s, event(failed, now.Add(-time.Hour)), event("EVT-OTHER", now.Add(-2*time.Hour)))
	addSession(t, s, "SES-1", &failed, rows.SessionFailed, now)
	addSession(t, s, "SES-2", &failed, rows.SessionFailed, now)
	page := read(t, s, set, "list_open_events", record.Record{})
	expect(t, "events", ids(page["events"], "event_id"), []string{failed, "EVT-OTHER"})
	expect(t, "sessions", ids(asRecords(page["events"])[0]["sessions"], "status"), []string{"FAILED", "FAILED"})
}

func TestAMergedEventLeavesTheListAndStaysReadable(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	addEvents(t, s, event("EVT-1", testkit.Now()), event("EVT-2", testkit.Now().Add(-time.Minute)))
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "EVT-1", "EVT-2"); err != nil {
			return err
		}
		_, err := eventsdb.Merge(ctx, tx, "EVT-1", "EVT-2")
		return err
	})
	expect(t, "open", ids(read(t, s, set, "list_open_events", record.Record{})["events"], "event_id"), []string{"EVT-1"})
	got := record.Map(read(t, s, set, "get_event", record.Record{"event_id": "EVT-2"}), "event")
	if got["lifecycle"] != "MERGED" || got["merged_into"] != "EVT-1" {
		t.Fatal(got)
	}
}

func TestTokensAddedByTheAnalysisDoNotIdentifyAnEvent(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	e := event("EVT-1", testkit.Now())
	e.TokenIDs, e.Assessment = []string{"bitcoin:BTC", "aave:AAVE"}, &rows.Assessment{AddedTokenIDs: []string{"aave:AAVE"}}
	addEvents(t, s, e)
	for token, want := range map[string][]string{"bitcoin:BTC": {"EVT-1"}, "aave:AAVE": {}} {
		page := read(t, s, set, "list_open_events", record.Record{"token_id": token})
		expect(t, token, ids(page["events"], "event_id"), want)
	}
}

func TestAnEventShowsWhatTheAnalystWasNotTold(t *testing.T) {
	s, set := testkit.Postgres(t), tools(t, noMarket{})
	e := event("EVT-1", testkit.Now().AddDate(0, 0, -9))
	edge := "EDG-1"
	e.Beneficiaries = &rows.Beneficiaries{
		MappedAt: "2026-12-20T00:00:00Z", Layers: map[string]rows.Layer{"VENUE_DEX": {Status: "UNKNOWN"}},
		LeastRepriced: &rows.LeastRepriced{EdgeID: &edge, Reason: "Lowest band"},
	}
	addEvents(t, s, e)
	due := testkit.Now().Add(-time.Hour)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: "WCH-1", EventID: "EVT-1", Kind: rows.WatchMilestone, Origin: eventdom.OriginAnalyst, Text: "Vote",
			SourceID: ptr("S15"), DueAt: &due, ExpiresAt: due.Add(time.Hour), Status: rows.WatchConfirmed, CreatedAt: due,
			FiredAt: &due,
		}); err != nil {
			return err
		}
		if err := eventsdb.AddCard(ctx, tx, rows.Card{
			EventID: "EVT-1", Version: 1, Kind: rows.CardFull, Class: rows.ClassLow, TokenIDs: []string{"bitcoin:BTC"},
			Body: rows.CardBody{Text: "START"}, Evidence: record.Record{}, Build: "build", CreatedAt: due,
		}); err != nil {
			return err
		}
		for i, id := range []string{"CAL-2", "CAL-1"} {
			token := fmt.Sprintf("token:%d", i)
			if _, err := eventsdb.OpenCall(ctx, tx, rows.Call{
				CallID: id, EventID: "EVT-1", TokenID: token, CardVersion: 1, OpenedAt: due.AddDate(0, 0, -8),
				EntryPrice: ptr(pydec.FromInt(1)),
			}); err != nil {
				return err
			}
			if _, err := eventsdb.CloseCall(ctx, tx, "EVT-1", token, "EXPIRED", due.Add(time.Minute)); err != nil {
				return err
			}
		}
		return nil
	})
	got := read(t, s, set, "get_event", record.Record{"event_id": "EVT-1"})
	shown := record.Map(got, "event")
	if shown["milestone_resolved"] != true || shown["call_expired"] != true ||
		record.PyStr(shown["call_expired_ids"]) != "['CAL-1', 'CAL-2']" {
		t.Fatal(canonical(t, shown))
	}
	maps := asRecords(got["beneficiary_maps"])
	if len(maps) != 1 || *maps[0]["least_repriced_edge"].(*string) != edge || maps[0]["least_repriced_reason"] != "Lowest band" {
		t.Fatal(canonical(t, got))
	}
}

func TestTheNewestTickerOfEachVenueCounts(t *testing.T) {
	ch := testkit.ClickHouse(t)
	set := tools(t, ch)
	const token, binance, okx = "bitcoin:BTC", "binance:spot:BTCUSDT", "okx:spot:BTC-USDT"
	now := testkit.Now()
	rest, socket := marketdata.RestSource("/ticker", false), marketdata.SourcePath("ws:ticker")
	addTicker(t, ch, binance, token, rest, now, "1", "10", 1)
	addTicker(t, ch, binance, token, rest, now, "2.50", "20", 2)
	addTicker(t, ch, binance, token, rest, now.Add(-time.Minute), "7", "7", 9)
	addTicker(t, ch, binance, token, rest, now.Add(time.Microsecond), "9", "9", 3)
	addTicker(t, ch, okx, token, rest, now, "3", "30", 5)
	addTicker(t, ch, okx, token, socket, now, "4", "", 4)
	other := marketdata.Reading{
		Instrument: marketdata.Instrument{InstrumentID: binance, TokenID: token, Venue: "binance"},
		Metric:     marketdata.Mark, TS: now, Source: rest, Value: pydec.FromInt(70000),
	}
	addReading(t, ch, other, 10)
	found, err := set.tickers(testkit.Context(t), set.registry.spots(token), now)
	must(t, err)
	if len(found) != 2 {
		t.Fatal(found)
	}
	if got := found[binance]; got.native.String() != "2.5" || got.usd.String() != "20" || !got.at.Equal(now) {
		t.Errorf("%+v", got)
	}
	if got := found[okx]; got.native.String() != "4" || got.usd != nil {
		t.Errorf("%+v", got)
	}
}

func TestPort_token_facts_are_bounded(t *testing.T) {
	s, ch := testkit.Postgres(t), testkit.ClickHouse(t)
	addSession(t, s, session, nil, rows.SessionOpen, testkit.Now())
	chart := make([]any, 5500)
	for day := range chart {
		chart[day] = []any{json.Number(fmt.Sprint(1296432000 + day*86400)), fmt.Sprint(day)}
	}
	schedule := []any{}
	for _, label := range []string{"Team", "Investors", "Ecosystem", "Treasury"} {
		for day := -30; day < 400; day++ {
			schedule = append(schedule, record.Record{
				"date": timeprec.ISO(testkit.Now().AddDate(0, 0, day).Add(time.Hour)), "qty": "1000", "label": label,
				"kind": "POTENTIAL_SUPPLY", "sale_inferred": false,
			})
		}
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, obs := range []rows.SupplyObs{
			{Kind: rows.SupplyFundamentals, TS: testkit.Now().Add(-time.Hour), Payload: record.Record{"totalDataChart": chart}},
			{Kind: rows.SupplyUnlocks, TS: testkit.Now().Add(-2 * time.Hour), Payload: record.Record{"unlocks": schedule}},
			{Kind: rows.SupplyUnlocks, TS: testkit.Now().Add(-time.Hour), Reason: ptr("SOURCE_FAILED")},
			{Kind: rows.SupplyLending, TS: testkit.Now().Add(time.Second), Payload: record.Record{"later": true}},
		} {
			obs.TokenID = "bitcoin:BTC"
			if err := capturedb.AddSupply(ctx, tx, obs); err != nil {
				return err
			}
		}
		return nil
	})
	got := dispatch(t, dispatcher(t, s, ch), "get_token_facts", "facts", `{"token_id":"bitcoin:BTC"}`)
	shown := object(t, got.Text)
	if len(got.Text) > resultLimit || shown["_truncated"] != nil || strings.Contains(got.Text, "later") {
		t.Fatalf("%s %d bytes %.300s", got.Status, len(got.Text), got.Text)
	}
	expect(t, "supply", ids(shown["supply_obs"], "kind"), []string{"FUNDAMENTALS", "UNLOCKS"})
	if count, _ := record.Int(record.Map(asRecords(shown["supply_obs"])[0], "totalDataChart"), "count"); count != 5500 {
		t.Error(count)
	}
	summary := record.Map(shown, "unlock_summary")
	if count, _ := record.Int(summary, "count"); count != 4*430 || len(asRecords(shown["unlocks"])) != 14 {
		t.Error(count, shown["unlocks"])
	}
	for _, label := range asRecords(summary["by_label"]) {
		if got := canonical(t, label["past_14d"]); got != `{"count":14,"qty":"14000"}` {
			t.Error(label["label"], got)
		}
	}
}

func TestTheRegistryIsReadThroughTheDispatcher(t *testing.T) {
	s := testkit.Postgres(t)
	addSession(t, s, session, nil, rows.SessionOpen, testkit.Now())
	d := dispatcher(t, s, noMarket{})
	whole := dispatch(t, d, "get_registry", "whole", `{}`)
	if whole.Status != rows.ToolOK || len(whole.Text) > resultLimit || object(t, whole.Text)["_truncated"] == nil {
		t.Errorf("%s %d", whole.Status, len(whole.Text))
	}
	one := object(t, dispatch(t, d, "get_registry", "one", `{"name":"CoW Protocol"}`).Text)
	if len(asRecords(one["entities"])) != 1 || len(asRecords(one["tokens"])) != 1 || one["name_identities"] == nil {
		t.Error(canonical(t, one))
	}
}
