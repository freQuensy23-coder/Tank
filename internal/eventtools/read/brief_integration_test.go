//go:build integration

package read

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type prices struct {
	answer record.Record
	fail   error
	wait   bool
	asked  []string
}

func (p *prices) Benchmark(
	ctx context.Context, instruments []string, start, end, knownBy time.Time,
) (record.Record, error) {
	left := ""
	if deadline, limited := ctx.Deadline(); limited && time.Until(deadline) <= 2*time.Second {
		left = " limited"
	}
	p.asked = append(p.asked, fmt.Sprintf("%d %s %s %s%s", len(instruments), timeprec.ISO(start), timeprec.ISO(end), timeprec.ISO(knownBy), left))
	if p.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return p.answer, p.fail
}

func priced() *prices {
	return &prices{answer: record.Record{
		"price_end": "1.25", "price_end_observed_at": "2026-12-23T23:58:00Z", "r_raw_venue": "binance:spot:WLDUSDT", "r_raw": -0.031249,
	}}
}

func briefOf(t *testing.T, s *store.Store, p *prices, itemID string) record.Record {
	t.Helper()
	subjects, err := pipeline.NewViews(testkit.Generation(t))
	must(t, err)
	b, err := NewBriefs(BriefDeps{Set: tools(t, noMarket{}), Subjects: subjects, Prices: p, Log: slog.New(slog.DiscardHandler)})
	must(t, err)
	brief, err := b.Brief(testkit.Context(t), s, itemID)
	must(t, err)
	return object(t, canonical(t, brief))
}

func incoming(title string) rows.Item {
	return rows.Item{ItemID: itemID, SourceID: "S01", Title: &title, Body: ptr("The contract was signed today.")}
}

func TestTheBriefNamesTheProjectItsEventsItsNewsAndItsToken(t *testing.T) {
	s := testkit.Postgres(t)
	item := incoming("Worldcoin wins a contract")
	item.Route = &rows.Route{Scores: map[string]float64{"EVT-5": 9}}
	addItem(t, s, item)
	for n := range 7 {
		e := event(fmt.Sprintf("EVT-%d", n), testkit.Now().Add(-time.Duration(n)*time.Hour))
		e.Entities = []rows.Entity{{EntityID: "world", Role: "SUBJECT"}}
		if n == 0 {
			e.Entities, e.TokenIDs = nil, []string{"world:WLD"}
		}
		addEvents(t, s, e)
	}
	addEvents(t, s, event("EVT-OTHER", testkit.Now()))
	addSession(t, s, session, "EVT-0", rows.SessionOpen, testkit.Now())
	addDecision(t, s, "EVT-0", session, "item:1", true, testkit.Now())
	for n := range 8 {
		addItem(t, s, rows.Item{
			ItemID: fmt.Sprintf("ITM-%026d", 10+n), SourceID: "S01", Title: ptr(fmt.Sprintf("Worldcoin news %d", n)),
			URL: ptr("https://example.org/news"), Body: ptr("SECRET BODY"), ObservedAt: testkit.Now().Add(-time.Duration(n+1) * 24 * time.Hour),
		})
	}
	addItem(t, s, rows.Item{ItemID: "web-1", SourceID: "WEB", Title: ptr("Worldcoin search result"), Status: rows.ItemEvidence})
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, obs := range []rows.SupplyObs{
			{Kind: rows.SupplyInventory, TS: testkit.Now().Add(-time.Hour), Payload: record.Record{"balances": []any{
				record.Record{"venue": "binance", "qty_native": "1000", "complete": true, "wallet_list_commit": "x"},
				record.Record{"venue": "okx", "qty_native": nil, "complete": false},
			}}},
			{Kind: rows.SupplyInventory, TS: testkit.Now(), Reason: ptr("SOURCE_FAILED"), Payload: record.Record{}},
			{Kind: rows.SupplyUnlocks, TS: testkit.Now().Add(-time.Hour), Payload: record.Record{"unlocks": []any{
				record.Record{"date": "2027-02-01T00:00:00Z", "qty": "9", "label": "Later"},
				record.Record{"date": "2027-01-02T00:00:00Z", "qty": "7", "label": "Team"},
				record.Record{"date": "2026-12-02T00:00:00Z", "qty": "8", "label": "Past"},
			}}},
		} {
			obs.TokenID = "world:WLD"
			if err := capturedb.AddSupply(ctx, tx, obs); err != nil {
				return err
			}
		}
		return nil
	})
	p := priced()
	brief := briefOf(t, s, p, itemID)
	about := asRecords(brief["possibly_about"])
	if len(about) != 1 || about[0]["entity_id"] != "world" || about[0]["named"] != "in the title" || !strings.Contains(record.Str(brief, "note"), "can be wrong") {
		t.Error(canonical(t, brief["possibly_about"]))
	}
	events := asRecords(brief["open_events"])
	expect(t, "events", ids(brief["open_events"], "event_key"), []string{"EVT-5", "EVT-0", "EVT-1", "EVT-2", "EVT-3"})
	if canonical(t, events[0]) != `{"event_key":"EVT-5","last_activity_at":"2026-12-23T19:00:00Z","last_decision":null,"statement":"News"}` ||
		events[1]["last_decision"] != "SEND" {
		t.Error(canonical(t, events))
	}
	expect(t, "items", ids(brief["recent_items"], "title"), []string{
		"Worldcoin news 0", "Worldcoin news 1", "Worldcoin news 2", "Worldcoin news 3", "Worldcoin news 4",
	})
	if strings.Contains(canonical(t, brief), "SECRET BODY") {
		t.Error("the brief carries the text of an old item")
	}
	expect(t, "price question", p.asked, []string{
		fmt.Sprintf("%d 2026-12-22T23:58:00Z 2026-12-23T23:58:00Z 2026-12-24T00:00:00Z limited", len(tools(t, noMarket{}).registry.spots("world:WLD"))),
	})
	want := `[{"exchange_inventory":{"observed_at":"2026-12-23T23:00:00Z","venues":[{"complete":true,"qty_native":"1000","venue":"binance"}]},` +
		`"next_unlock":{"date":"2027-01-02T00:00:00Z","label":"Team","qty":"7"},` +
		`"price":{"instrument_id":"binance:spot:WLDUSDT","move_24h_percent":-3.12,"observed_at":"2026-12-23T23:58:00Z","value":"1.25"},` +
		`"token_id":"world:WLD"}]`
	if got := canonical(t, brief["tokens"]); got != want {
		t.Errorf("tokens\n got %s\nwant %s", got, want)
	}
}

func TestAnItemWithoutAKnownProjectAsksNothing(t *testing.T) {
	s, p := testkit.Postgres(t), priced()
	addItem(t, s, incoming("A bank opens an office"))
	if got := canonical(t, briefOf(t, s, p, itemID)); got != `{"possibly_about":null}` && got != `{}` || len(p.asked) != 0 {
		t.Fatal(got, p.asked)
	}
}

func TestAMissingPriceNeverFailsTheBrief(t *testing.T) {
	s := testkit.Postgres(t)
	addItem(t, s, incoming("Worldcoin wins a contract"))
	for name, c := range map[string]struct {
		prices *prices
		want   string
	}{
		"refused": {&prices{fail: errors.New("connection refused")}, "MARKET_DATA_UNAVAILABLE"},
		"slow":    {&prices{wait: true}, "MARKET_DATA_UNAVAILABLE"},
		"stale":   {&prices{answer: record.Record{"price_end": nil}}, "NO_RECENT_CANDLE"},
	} {
		token := asRecords(briefOf(t, s, c.prices, itemID)["tokens"])[0]
		if token["price"] != nil || token["price_reason"] != c.want || token["next_unlock_reason"] != "NOT_STORED" ||
			token["exchange_inventory_reason"] != "NOT_STORED" {
			t.Errorf("%s: %s", name, canonical(t, token))
		}
	}
}

func TestACancelledTurnEndsTheBrief(t *testing.T) {
	s := testkit.Postgres(t)
	addItem(t, s, incoming("Worldcoin wins a contract"))
	subjects, err := pipeline.NewViews(testkit.Generation(t))
	must(t, err)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	b, err := NewBriefs(BriefDeps{
		Set: tools(t, noMarket{}), Subjects: subjects, Prices: stopping(cancel), Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	if _, err := b.Brief(ctx, s, itemID); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type stopping func()

func (s stopping) Benchmark(ctx context.Context, _ []string, _, _, _ time.Time) (record.Record, error) {
	s()
	return nil, ctx.Err()
}

func TestTheBriefStaysSmall(t *testing.T) {
	s := testkit.Postgres(t)
	addItem(t, s, incoming("Worldcoin wins a contract"))
	long := "Worldcoin " + strings.Repeat("слово ", 300)
	for n := range 5 {
		e := event(fmt.Sprintf("EVT-%d", n), testkit.Now().Add(-time.Duration(n)*time.Hour))
		e.Statement, e.Entities = long, []rows.Entity{{EntityID: "world", Role: "SUBJECT"}}
		addEvents(t, s, e)
		addItem(t, s, rows.Item{
			ItemID: fmt.Sprintf("ITM-%026d", 10+n), SourceID: "S01", Title: &long, URL: ptr("https://example.org/" + strings.Repeat("x", 900)),
			ObservedAt: testkit.Now().Add(-time.Duration(n+1) * time.Hour),
		})
	}
	brief := briefOf(t, s, priced(), itemID)
	if size := len(canonical(t, brief)); size > briefBytes || size < briefBytes/2 {
		t.Errorf("%d bytes", size)
	}
	if len(asRecords(brief["open_events"])) != 5 || len(asRecords(brief["recent_items"])) == 5 {
		t.Error("the oldest items must go first")
	}
	if names := ids(brief["open_events"], "event_key"); !slices.IsSorted(names) {
		t.Error(names)
	}
}
