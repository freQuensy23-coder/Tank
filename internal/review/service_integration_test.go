//go:build integration

package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var opened = time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC)

type world struct {
	service *Service
	store   *store.Store
	market  *clickhouse.Client
	clock   *clock.Fake
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{store: testkit.Postgres(t), market: testkit.ClickHouse(t), clock: testkit.Clock()}
	service, err := New(Deps{Store: w.store, ClickHouse: w.market, Clock: w.clock})
	must(t, err)
	w.service = service
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (w world) write(t *testing.T, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, w.store.InTx(testkit.Context(t), fn))
}

func (w world) event(t *testing.T, id string, class rows.EventClass, known time.Time) {
	t.Helper()
	e := rows.Event{
		EventID: id, Statement: "statement of " + id, TokenIDs: []string{"T1"}, Lifecycle: rows.LifecycleOpen, Stage: "LIVE",
		Certainty: "HIGH", KnownAt: known, LastNewsAt: known,
	}
	if class != "" {
		e.Class, e.MajorAt = &class, &known
	}
	w.write(t, func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, e) })
}

func (w world) card(t *testing.T, eventID string, version int32, created time.Time, change func(*rows.Card)) {
	t.Helper()
	c := rows.Card{
		EventID: eventID, Version: version, Kind: rows.CardFull, Class: rows.ClassMajor, TokenIDs: []string{"T1"},
		Body: rows.CardBody{Text: "START"}, Evidence: record.Record{}, Build: "b1", CreatedAt: created,
	}
	if change != nil {
		change(&c)
	}
	w.write(t, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddCard(ctx, tx, c) })
}

func (w world) deliver(t *testing.T, eventID string, version int32, status string, sent *time.Time) {
	t.Helper()
	_, err := w.store.Exec(testkit.Context(t), `INSERT INTO tank.telegram_messages
	(direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, attempts, created_at, sent_at)
VALUES ('OUT', 'CARD', $1, -100, $2, $3, $4, $5, 2, $6, $7)`,
		rows.TelegramKeyCard(eventID, version), 1000*int64(eventID[len(eventID)-1]-'1')+int64(version)+500, eventID, version, status, opened, sent)
	must(t, err)
}

func (w world) analysis(t *testing.T, id, eventID string, truth record.Record, class string) {
	t.Helper()
	w.write(t, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddAnalysis(ctx, tx, rows.Analysis{
			AnalysisID: id, EventID: eventID, TokenID: "T1", Cutoff: opened, CreatedAt: opened, MoveClass: &class, Truth: truth, Build: "b1",
		})
	})
}

func plain(t *testing.T, value any) record.Record {
	t.Helper()
	data, err := record.Dumps(value, record.Style{})
	must(t, err)
	decoded, err := record.DecodeRecord(data)
	must(t, err)
	return decoded
}

func compact(t *testing.T, value any) string {
	t.Helper()
	data, err := record.Dumps(value, record.Style{SortKeys: true})
	must(t, err)
	return string(data)
}

func expect(t *testing.T, what string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func refused(t *testing.T, err error, kind, text string) {
	t.Helper()
	if err == nil || err.Error() != text || fault.KindOf(err) != kind {
		t.Fatalf("got %s %v, want %s %s", fault.KindOf(err), err, kind, text)
	}
}

func TestListPagesOfEqualTimesNeitherLoseNorRepeatACard(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"b", "a:1", "B"} {
		w.event(t, id, "", opened)
		for version := range int32(3) {
			w.card(t, id, version+1, opened, nil)
		}
	}
	w.card(t, "b", 4, opened.Add(time.Hour), nil)
	var seen []string
	page := Page{Limit: 2}
	for {
		found, err := w.service.List(testkit.Context(t), page)
		must(t, err)
		document := plain(t, found)
		for _, card := range record.List(document, "cards") {
			row := card.(record.Record)
			seen = append(seen, fmt.Sprintf("%s:%v", row["event_id"], row["version"]))
		}
		next := record.Path(document, "pagination", "next_after")
		expect(t, "has_more", record.Path(document, "pagination", "has_more"), next != nil)
		if next == nil {
			break
		}
		page.After, err = ParseCursor(compact(t, next))
		must(t, err)
	}
	expect(t, "cards", strings.Join(seen, " "), "B:1 B:2 B:3 a:1:1 a:1:2 a:1:3 b:1 b:2 b:3 b:4")
	later := opened.Add(time.Minute)
	for name, c := range map[string]struct {
		page Page
		want int
	}{
		"event":    {Page{Limit: 100, EventID: "b"}, 4},
		"versions": {Page{Limit: 100, EventID: "b", Versions: []int32{2, 4, 9}}, 2},
		"since":    {Page{Limit: 100, Since: &later}, 1},
		"until":    {Page{Limit: 100, Until: &later}, 9},
		"at start": {Page{Limit: 100, Since: &opened, Until: &opened}, 0},
	} {
		found, err := w.service.List(testkit.Context(t), c.page)
		must(t, err)
		expect(t, name, record.Path(plain(t, found), "pagination", "returned"), c.want)
	}
	for _, limit := range []int{0, 10001} {
		_, err := w.service.List(testkit.Context(t), Page{Limit: limit})
		refused(t, err, "ValueError", "limit must be 1..10000")
	}
}

func TestLabelsKeepTheReviewerAndTheNotes(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	w.event(t, "E1", "", opened)
	w.event(t, "silent", "", opened)
	w.card(t, "E1", 1, opened, nil)
	w.card(t, "E1", 2, opened, nil)
	first := int32(1)
	reason := "OLD_NEWS"
	for _, label := range []Label{
		{EventID: "E1", Label: "NOISE", Reviewer: "ann", Notes: "seen twice"},
		{EventID: "E1", Label: "CATCH", Reviewer: "bob", Version: &first},
		{EventID: "silent", Label: "MISS", Reviewer: "eve", MissReason: &reason, Notes: "no card"},
		{EventID: "silent", Label: "CORRECT_SILENCE", Reviewer: "ann"},
	} {
		_, err := w.service.Label(ctx, label)
		must(t, err)
		w.clock.Advance(time.Second)
	}
	shown, err := w.service.Show(ctx, Page{EventID: "E1", Limit: 100})
	must(t, err)
	expect(t, "card labels", compact(t, plain(t, shown)["reviews"]), `[{"at": "2026-12-24T00:00:00Z", "label": "NOISE", "miss_reason": null, "notes": "seen twice", "reason": "seen twice", "reviewer": "ann", "version": 2}, {"at": "2026-12-24T00:00:01Z", "label": "CATCH", "miss_reason": null, "notes": "", "reason": null, "reviewer": "bob", "version": 1}]`)
	shown, err = w.service.Show(ctx, Page{EventID: "silent", Limit: 100})
	must(t, err)
	expect(t, "event labels", compact(t, plain(t, shown)["reviews"]), `[{"at": "2026-12-24T00:00:02Z", "label": "MISS", "miss_reason": "OLD_NEWS", "notes": "no card", "reason": "OLD_NEWS", "reviewer": "eve", "version": null}, {"at": "2026-12-24T00:00:03Z", "label": "CORRECT_SILENCE", "miss_reason": null, "notes": "", "reason": null, "reviewer": "ann", "version": null}]`)

	nine := int32(9)
	for _, c := range []struct {
		label      Label
		kind, text string
	}{
		{Label{EventID: "E1", Label: "MISS", Reviewer: "a"}, "UsageError", "MISS requires --miss-reason"},
		{Label{EventID: "nobody", Label: "NOISE", Reviewer: "a"}, "ValueError", "Unknown review subject"},
		{Label{EventID: "E1", Label: "NOISE", Reviewer: "a", Version: &nine}, "ValueError", "Unknown alert version for review label"},
		{Label{EventID: "E1", Label: "CORRECT_SILENCE", Reviewer: "a", Version: &first}, "UsageError", "--version applies to a card label"},
		{Label{EventID: "silent", Label: "NOISE", Reviewer: "a"}, "UsageError", "NOISE applies to a card; the event has none"},
	} {
		_, err := w.service.Label(ctx, c.label)
		refused(t, err, c.kind, c.text)
	}
}

func TestLabelsGivenAtOnceAreAllStored(t *testing.T) {
	w := newWorld(t)
	w.event(t, "E1", "", opened)
	w.card(t, "E1", 1, opened, nil)
	group, ctx := errgroup.WithContext(testkit.Context(t))
	for i := range 12 {
		label := Label{EventID: "E1", Label: "NOISE", Reviewer: fmt.Sprintf("r%d", i)}
		if i%2 == 0 {
			label.Label = "CORRECT_SILENCE"
		}
		group.Go(func() error {
			_, err := w.service.Label(ctx, label)
			return err
		})
	}
	must(t, group.Wait())
	shown, err := w.service.Show(testkit.Context(t), Page{EventID: "E1", Limit: 1})
	must(t, err)
	reviewers := map[string]bool{}
	for _, review := range record.List(plain(t, shown), "reviews") {
		reviewers[record.Str(review.(record.Record), "reviewer")] = true
	}
	expect(t, "reviewers", len(reviewers), 12)
}

func flow(instrument string, minute time.Time, change func(*marketdata.FlowBar)) marketdata.FlowBar {
	last, err := json.Marshal(map[string]any{"trade_id": "t", "price": "101", "ts": minute.Add(59 * time.Second)})
	if err != nil {
		panic(err)
	}
	bar := marketdata.FlowBar{
		Instrument: marketdata.Instrument{InstrumentID: instrument}, MinuteStart: minute, BuyQty: pydec.FromInt(2), SellQty: pydec.FromInt(1),
		SumSqQty: pydec.FromInt(5), NBuy: 2, NSell: 1, H: ref(pydec.FromInt(103)), L: ref(pydec.FromInt(99)), C: ref(pydec.FromInt(101)),
		LastTrade: ref(string(last)), Complete: true,
	}
	if change != nil {
		change(&bar)
	}
	return bar
}

func (w world) bars(t *testing.T, recorded time.Time, bars ...marketdata.FlowBar) {
	t.Helper()
	values := make([]marketdata.Row, len(bars))
	for i, bar := range bars {
		values[i] = bar
	}
	must(t, marketdb.Insert(testkit.Context(t), w.market, w.market.Database(), marketdata.FlowBarsTable, values, recorded, uint64(recorded.UnixMicro())))
}

func (w world) hour(t *testing.T, instrument string, start time.Time, minutes int, change func(i int, b *marketdata.FlowBar)) {
	t.Helper()
	var bars []marketdata.FlowBar
	for i := range minutes {
		bars = append(bars, flow(instrument, start.Add(time.Duration(i)*time.Minute), func(b *marketdata.FlowBar) {
			if change != nil {
				change(i, b)
			}
		}))
	}
	w.bars(t, start.Add(2*time.Hour), bars...)
}

func evidenceOf(analysisID string) record.Record {
	return record.Record{
		"event": record.Record{"known_to_us_at": "2026-09-30T23:55:00Z", "public_at": "2026-09-30T23:54:00Z", "public_precision": "EXACT"},
		"decisions": record.Record{"T1": record.Record{
			"analysis_id": analysisID, "action": "START",
			"decision": record.Record{"outlook": record.Record{"best_horizon": "H1", "direction": "BULLISH"}},
		}},
	}
}

func relative(venue string) record.Record {
	return record.Record{
		"decisive_facts": []any{"spot led"},
		"relative": record.Record{
			"ref_venue": venue, "entry_ref_price": "100", "beta_btc": 1, "normal_ranges": record.Record{"W1H": record.Record{"value": []any{-0.02, 0.02}}},
			"outcome_btc_reference": record.Record{"instrument_id": "btc", "entry_ref_price": "101"},
		},
	}
}

func TestShowMeasuresTheOutcomeFromStoredBars(t *testing.T) {
	w := newWorld(t)
	empty := func(b *marketdata.FlowBar) { b.NBuy, b.NSell, b.H, b.L, b.C, b.LastTrade = 0, 0, nil, nil, nil, nil }
	w.hour(t, "btc", opened, 60, nil)
	w.hour(t, "whole", opened, 60, func(i int, b *marketdata.FlowBar) {
		if i == 20 {
			empty(b)
		}
		if i == 30 {
			b.H, b.L = ref(pydec.FromInt(110)), ref(pydec.FromInt(90))
		}
	})
	w.hour(t, "missing", opened, 59, nil)
	w.hour(t, "incomplete", opened, 60, func(i int, b *marketdata.FlowBar) { b.Complete = i != 7 })
	w.hour(t, "late", opened, 59, nil)
	w.bars(t, testkit.Now().Add(time.Second), flow("late", opened.Add(59*time.Minute), nil))
	w.hour(t, "repaired", opened, 60, func(i int, b *marketdata.FlowBar) { b.Complete = i != 7 })
	w.bars(t, opened.Add(3*time.Hour), flow("repaired", opened.Add(7*time.Minute), nil))
	venues := []string{"whole", "missing", "incomplete", "late", "repaired"}
	w.event(t, "E1", rows.ClassMajor, opened)
	for i, venue := range venues {
		w.analysis(t, venue, "E1", relative(venue), "SPOT_LED")
		w.card(t, "E1", int32(i+1), opened.Add(time.Duration(i)*time.Minute), func(c *rows.Card) {
			c.AnalysisIDs, c.Evidence = []string{venue}, evidenceOf(venue)
		})
	}
	token := "T1"
	w.write(t, func(ctx context.Context, tx store.Tx) error {
		for i, at := range []time.Duration{0, time.Hour} {
			watch := rows.Watch{
				WatchID: fmt.Sprintf("W%d", i), EventID: "E1", TokenID: &token, Kind: rows.WatchMetric, Origin: "DECISION", Text: "close below",
				Expr: record.Record{"op": "<"}, ExpiresAt: opened.Add(24 * time.Hour), Status: rows.WatchFired, FiredAt: ref(opened.Add(at)), CreatedAt: opened,
			}
			if err := eventsdb.AddWatch(ctx, tx, watch); err != nil {
				return err
			}
		}
		return nil
	})
	w.deliver(t, "E1", 1, "SENT", ref(opened.Add(90*time.Second)))
	shown, err := w.service.Show(testkit.Context(t), Page{EventID: "E1", Limit: 100})
	must(t, err)
	if _, err := record.Dumps(shown, record.FileStyle); err != nil {
		t.Fatal(err)
	}
	versions := record.List(plain(t, shown), "versions")
	outcomes := map[string]record.Record{}
	for i, venue := range venues {
		outcomes[venue] = record.List(versions[i].(record.Record), "outcomes")[0].(record.Record)
	}
	best := outcomes["whole"]
	expect(t, compact(t, best), best["status"], "COMPLETED")
	expect(t, "moves", compact(t, []any{best["realized_return"], best["mfe"], best["mae"], best["direction_correct"]}), "[0.01, 0.1, -0.1, false]")
	expect(t, "fired", compact(t, best["conditions_fired"]), `[{"fired_at": "2026-10-01T00:00:00Z", "watch_id": "W0"}]`)
	expect(t, "repaired", outcomes["repaired"]["status"], "COMPLETED")
	for venue, minutes := range map[string]int{"missing": 59, "incomplete": 60, "late": 59} {
		found := outcomes[venue]
		expect(t, venue, found["status"], "UNAVAILABLE")
		expect(t, venue, found["reason"], "PARTIAL_BOUNDARY_OR_INCOMPLETE_MARKET_DATA")
		expect(t, venue, record.Path(found, "coverage", "complete_minutes"), minutes)
		expect(t, venue, record.Path(found, "coverage", "reason"), "TYPED_FLOW_OR_REFERENCE_INCOMPLETE")
		expect(t, venue, found["realized_return"], nil)
	}
	first := versions[0].(record.Record)
	expect(t, "evidence", record.Path(first, "evidence", "valid"), true)
	expect(t, "delivery", compact(t, first["delivery"]), `{"attempts": 2, "created_at": "2026-10-01T00:00:00Z", "error": null, "message_id": 501, "sent_at": "2026-10-01T00:01:30Z", "status": "SENT"}`)
	expect(t, "no delivery", versions[1].(record.Record)["delivery"], nil)
}

func TestShowJoinsTheStoredPartsOfTheEdgeMinutes(t *testing.T) {
	w := newWorld(t)
	start := opened.Add(30 * time.Second)
	edge := func(from, to time.Time) *string {
		part, err := json.Marshal([]any{map[string]any{
			"start": from, "end": to, "complete": true, "observed_at": to, "n_buy": 1, "n_sell": 0, "high": "120", "low": "100",
			"last_trade": map[string]any{"trade_id": "e", "price": "107", "ts": from.Add(time.Second)},
		}})
		must(t, err)
		return ref(string(part))
	}
	w.hour(t, "venue", opened, 61, func(i int, b *marketdata.FlowBar) {
		switch i {
		case 0:
			b.Complete, b.BoundarySegments = false, edge(start, opened.Add(time.Minute))
		case 60:
			b.Complete, b.BoundarySegments = false, edge(opened.Add(time.Hour), start.Add(time.Hour))
		}
	})
	found, err := Outcome(testkit.Context(t), Decision{
		AnalysisID: "A", TokenID: "T1", Start: start, Outlook: record.Record{"best_horizon": "H1"}, Truth: relative("venue"),
	}, nil, w.service.series, testkit.Now())
	must(t, err)
	document := plain(t, found)
	expect(t, "outcome", compact(t, []any{document["status"], document["realized_return"], document["mfe"]}), `["COMPLETED", 0.07, 0.2]`)
}

func TestShowNamesAMissingAnalysis(t *testing.T) {
	w := newWorld(t)
	w.event(t, "E1", "", opened)
	w.card(t, "E1", 1, opened, func(c *rows.Card) { c.AnalysisIDs, c.Evidence = []string{"gone"}, evidenceOf("gone") })
	shown, err := w.service.Show(testkit.Context(t), Page{EventID: "E1", Limit: 1})
	must(t, err)
	version := record.List(plain(t, shown), "versions")[0].(record.Record)
	expect(t, "evidence", compact(t, version["evidence"]), `{"payload": null, "reason": "MISSING_ANALYSIS", "valid": false}`)
	expect(t, "outcomes", compact(t, version["outcomes"]), "[]")
	shown, err = w.service.Show(testkit.Context(t), Page{EventID: "nobody", Limit: 1})
	must(t, err)
	expect(t, "unknown", compact(t, plain(t, shown)), `{"pagination": {"has_more": false, "limit": 1, "next_after": null, "returned": 0}, "reviews": [], "subject": "nobody", "versions": []}`)
}

func TestMetricsReadTheLedger(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	known := time.Date(2026, time.September, 30, 23, 55, 0, 0, time.UTC)
	w.event(t, "E1", rows.ClassMajor, known)
	w.event(t, "E2", "", known)
	_, err := w.store.Exec(ctx, `UPDATE tank.events SET public_at = known_at - interval '30 seconds', public_precision = 'EXACT'`)
	must(t, err)
	for event, source := range map[string]string{"E1": "S14", "E2": "S30"} {
		_, err := w.store.Exec(ctx, `INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
VALUES ($1::text, $2, $1::text, $3::timestamptz, 'WITH_AGENT')`, "I"+event, source, known)
		must(t, err)
		w.write(t, func(ctx context.Context, tx store.Tx) error {
			return eventsdb.AddReading(ctx, tx, rows.Reading{ReadingID: "R" + event, EventID: event, ItemID: "I" + event, Link: rows.LinkOrigin, CreatedAt: known})
		})
	}
	w.analysis(t, "A1", "E1", relative("v"), "SPOT_LED")
	w.card(t, "E1", 1, opened, func(c *rows.Card) { c.AnalysisIDs, c.Evidence = []string{"A1"}, evidenceOf("A1") })
	w.deliver(t, "E1", 1, "SENT", ref(known.Add(400*time.Second)))
	_, err = w.service.Label(ctx, Label{EventID: "E1", Label: "NOISE", Reviewer: "ann"})
	must(t, err)
	w.clock.Advance(time.Second)
	_, err = w.service.Label(ctx, Label{EventID: "E1", Label: "CATCH", Reviewer: "ann"})
	must(t, err)
	w.clock.Advance(time.Second)
	checks, err := ParseChecks([]byte(`[{"event_id": "E1", "version": 1, "reviewer": "ann", "reason": "read", "state_overstated": false,
 "usd_oi_new_positions": true, "secondary_exists": true, "secondary_accepted": true, "reproducible_verdict": true}]`))
	must(t, err)
	found, err := w.service.Metrics(ctx, known.Add(-time.Hour), opened.Add(time.Hour), checks)
	must(t, err)
	metrics := record.Map(plain(t, found), "metrics")
	want := map[string]string{
		"S2": "PASS", "S3": "PASS", "S4": "FAIL", "S5": "UNVERIFIED", "S6": "PASS", "S7": "PASS", "S8_low_material": "PASS",
		"S8_major_noise": "PASS", "S9": "PASS",
	}
	for name, status := range want {
		expect(t, name, record.Path(metrics, name, "status"), status)
	}
	expect(t, "S1", compact(t, metrics["S1"]), `{"known_to_sent": {"coverage": 1.0, "denominator": 1, "eligible": 1, "seconds": 400.0, "status": "PASS"}, "public_to_known": {"coverage": 1.0, "denominator": 1, "eligible": 1, "precision_counts": {"DAY": 0, "EXACT": 1, "HOUR": 0, "UNKNOWN": 0}, "seconds": 30.0, "status": "PASS"}}`)
	_, err = w.service.Metrics(ctx, opened, opened, Checks{})
	refused(t, err, "ValueError", "a nonempty explicit period is required")
}

func TestPreliminaryCardsAndUpdatesAreNotTheFirstOrdinaryCard(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	known := opened.Add(-time.Hour)
	frozen := record.Record{"event": record.Record{"known_to_us_at": known.Format(time.RFC3339)}}
	card := func(event string, version int32, kind rows.CardKind, class rows.EventClass, status string, sent time.Duration) {
		w.card(t, event, version, opened.Add(time.Duration(version)*time.Minute), func(c *rows.Card) {
			c.Kind, c.Class, c.Evidence = kind, class, frozen
		})
		var at *time.Time
		if status == "SENT" {
			at = ref(known.Add(sent))
		}
		w.deliver(t, event, version, status, at)
	}
	for _, id := range []string{"E1", "E2", "E3"} {
		w.event(t, id, rows.ClassMajor, known)
	}
	card("E1", 1, rows.CardPreliminary, rows.ClassMaterial, "SENT", time.Second)
	card("E1", 2, rows.CardFull, rows.ClassMajor, "FAILED", 0)
	card("E1", 3, rows.CardFull, rows.ClassMajor, "SENT", 100*time.Second)
	card("E1", 4, rows.CardUpdate, rows.ClassMajor, "SENT", 50*time.Hour)
	card("E2", 1, rows.CardPreliminary, rows.ClassMaterial, "SENT", 5*time.Second)
	card("E3", 1, rows.CardPartial, rows.ClassShock, "SENT", 200*time.Second)
	card("E3", 2, rows.CardFull, rows.ClassShock, "SENT", 40*time.Hour)
	metrics := func() record.Record {
		found, err := w.service.Metrics(ctx, known, opened.Add(time.Hour), Checks{})
		must(t, err)
		return record.Map(plain(t, found), "metrics")
	}
	got := metrics()
	expect(t, "sent", compact(t, record.Path(got, "S1", "known_to_sent")),
		`{"coverage": 1.0, "denominator": 2, "eligible": 2, "seconds": 150.0, "status": "PASS"}`)
	expect(t, "low", compact(t, got["S8_low_material"]),
		`{"coverage": 1.0, "denominator": 5, "eligible": 5, "numerator": 0, "status": "PASS", "value": 0}`)
	expect(t, "noise", record.Path(got, "S8_major_noise", "eligible"), 5)
	card("E2", 2, rows.CardFull, rows.ClassMaterial, "FAILED", 0)
	got = metrics()
	expect(t, "undelivered", compact(t, record.Path(got, "S1", "known_to_sent")),
		`{"coverage": 0.6666666666666666, "denominator": 2, "eligible": 3, "seconds": 150.0, "status": "UNVERIFIED"}`)
	expect(t, "ordinary low", record.Path(got, "S8_low_material", "status"), "FAIL")
}

func TestOnlyAnAttemptedDeliveryCountsForTheVerdict(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	w.event(t, "E1", rows.ClassMajor, opened)
	deliveries := []struct {
		status   string
		attempts int
		counted  bool
	}{{"PENDING", 0, false}, {"PENDING", 1, true}, {"SUPERSEDED", 0, false}, {"SUPERSEDED", 2, true}, {"FAILED", 0, true}, {"SENT", 0, true}}
	audits := []string{}
	for i, d := range deliveries {
		version := int32(i + 1)
		w.card(t, "E1", version, opened.Add(time.Duration(i)*time.Minute), nil)
		w.deliver(t, "E1", version, d.status, ref(opened))
		_, err := w.store.Exec(ctx, "UPDATE tank.telegram_messages SET attempts = $1 WHERE card_version = $2", d.attempts, version)
		must(t, err)
		audits = append(audits, fmt.Sprintf(`{"event_id": "E1", "version": %d, "reviewer": "ann", "reason": "read", "reproducible_verdict": true}`, version))
	}
	checks, err := ParseChecks([]byte("[" + strings.Join(audits, ",") + "]"))
	must(t, err)
	for i, d := range deliveries {
		from := opened.Add(time.Duration(i) * time.Minute)
		found, err := w.service.Metrics(ctx, from, from.Add(time.Minute), checks)
		must(t, err)
		numerator := 0
		if d.counted {
			numerator = 1
		}
		expect(t, fmt.Sprintf("S9 of %+v", d), record.Path(plain(t, found), "metrics", "S9", "numerator"), numerator)
	}
}
