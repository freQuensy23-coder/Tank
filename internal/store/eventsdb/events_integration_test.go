//go:build integration

package eventsdb_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func fullEvent(id string) rows.Event {
	e := event(id)
	e.Entities = []rows.Entity{{EntityID: "aave", Name: "Aave", Role: "SUBJECT"}, {EntityID: "x", Role: "OTHER"}}
	e.StageVerified = true
	e.NegativeMarker, e.CertaintyReason, e.Freshness = ptr("PAUSED"), ptr("official"), ptr("FRESH")
	e.EventTime, e.PublicAt, e.PublicPrecision = ptr(at.Add(time.Hour)), ptr(at.Add(-time.Hour)), ptr(rows.PrecisionExact)
	e.Class, e.MajorAt = ptr(rows.ClassMajor), ptr(at)
	e.Assessment = &rows.Assessment{
		Dims:         record.Record{"magnitude": record.Record{"value": 8.0, "whole": 8}},
		ClassReasons: []string{"large"}, Magnitude: record.Record{"kind": "USAGE_REVENUE"}, Horizon: record.Record{"impact_start": "NOW"},
		CaptureChains: []record.Record{{"token_id": "AAVE"}}, AssessedAt: "2020-03-01T12:00:00Z", AddedTokenIDs: []string{"UNI"},
	}
	e.Beneficiaries = &rows.Beneficiaries{
		MappedAt: "2020-03-01T12:00:00Z", Layers: map[string]rows.Layer{"DIRECT": {Status: "FOUND", Edges: []string{"EDG-1"}, Note: ptr("n")}},
		AnalysisSet: []string{"AAVE"}, LeastRepriced: &rows.LeastRepriced{EdgeID: ptr("EDG-1"), Reason: "r"},
		Edges: []record.Record{{"edge_id": "EDG-1", "current": true}}, AddedTokenIDs: []string{},
	}
	e.Reviews = []rows.Review{{Label: "CATCH", At: "2020-03-01T12:00:00Z", Reviewer: "r"}}
	return e
}

func TestAnEventIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	want := fullEvent("EVT-1")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, want) })
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	if value := record.PyStr(record.Path(stored.Assessment.Dims, "magnitude", "value")); value != "8.0" {
		t.Fatalf("a float became %s", value)
	}
	expect(t, "numbers", text(t, s, "SELECT (assessment -> 'dims' -> 'magnitude')::text FROM tank.events"), `{"value": 8.0, "whole": 8}`)
	stored.Assessment.Dims = want.Assessment.Dims
	same(t, "event", stored, want)

	none, err := eventsdb.Get(ctx, s, "EVT-9")
	if none != nil || err != nil {
		t.Fatalf("%v %v", none, err)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.Insert(ctx, tx, rows.Event{EventID: "EVT-2", Statement: "a\x00b\xed\xa0\x80", Lifecycle: "OPEN", Certainty: "LOW", KnownAt: at, LastNewsAt: at,
			CertaintyReason: ptr("c\x00d"), TokenIDs: []string{"UNRESOLVED:x\x00y"}})
	})
	expect(t, "empty documents and cleaned texts",
		text(t, s, "SELECT concat_ws('|', statement, certainty_reason, token_ids, entities, reviews, assessment IS NULL, beneficiaries IS NULL) FROM tank.events WHERE event_id = 'EVT-2'"),
		"ab|cd|{UNRESOLVED:xy}|[]|[]|t|t")
}

func TestSaveKeepsWhatMayOnlyMoveOneWay(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, fullEvent("EVT-1")) })
	next := event("EVT-1")
	next.Statement, next.Stage, next.Lifecycle = "new", "APPROVED", rows.LifecycleInvalidated
	next.KnownAt, next.LastNewsAt = at.Add(time.Hour), at.Add(-time.Hour)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Save(ctx, tx, next) })
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	want := next
	want.KnownAt, want.LastNewsAt, want.MajorAt = at, at, ptr(at)
	want.Entities, want.Reviews = []rows.Entity{}, fullEvent("EVT-1").Reviews
	same(t, "saved event", stored, want)

	next.KnownAt, next.LastNewsAt, next.MajorAt = at.Add(-time.Hour), at.Add(time.Hour), ptr(at.Add(time.Hour))
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Save(ctx, tx, next) })
	stored, err = eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	if !stored.KnownAt.Equal(at.Add(-time.Hour)) || !stored.LastNewsAt.Equal(at.Add(time.Hour)) || !stored.MajorAt.Equal(at) {
		t.Fatalf("%v %v %v", stored.KnownAt, stored.LastNewsAt, stored.MajorAt)
	}
}

func TestSaveDoesNotReviveAMergedEvent(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	mergeInto(t, s, "EVT-1", "EVT-2")
	save := func(e rows.Event) error {
		return s.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return eventsdb.Save(ctx, tx, e) })
	}
	if err := save(event("EVT-2")); !errors.Is(err, eventsdb.ErrMerged) {
		t.Fatal(err)
	}
	if err := save(event("EVT-9")); !errors.Is(err, eventsdb.ErrNotFound) || err.Error() != "Missing evt.events: EVT-9" {
		t.Fatal(err)
	}
	merged, err := eventsdb.Get(ctx, s, "EVT-2")
	must(t, err)
	merged.Statement = "still merged"
	must(t, save(*merged))
}

func TestReviewsAreAppended(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	addCard(t, s, card("EVT-1", 1, rows.CardFull, at), "PENDING")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(
			eventsdb.AddReview(ctx, tx, "EVT-1", rows.Review{Label: "LATE", Notes: "a"}),
			eventsdb.AddReview(ctx, tx, "EVT-1", rows.Review{Label: "NOISE", MissReason: ptr("m")}),
			eventsdb.AddCardReview(ctx, tx, "EVT-1", 1, rows.Review{Label: "CATCH"}),
			eventsdb.AddCardReview(ctx, tx, "EVT-1", 1, rows.Review{Label: "FALSE_ALARM", Reviewer: "r"}))
	})
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	same(t, "event reviews", stored.Reviews, []rows.Review{{Label: "LATE", Notes: "a"}, {Label: "NOISE", MissReason: ptr("m")}})
	sent, err := eventsdb.Card(ctx, s, "EVT-1", 1)
	must(t, err)
	same(t, "card reviews", sent.Reviews, []rows.Review{{Label: "CATCH"}, {Label: "FALSE_ALARM", Reviewer: "r"}})
	for want, add := range map[string]func(ctx context.Context, tx store.Tx) error{
		"Missing evt.events: EVT-9": func(ctx context.Context, tx store.Tx) error {
			return eventsdb.AddReview(ctx, tx, "EVT-9", rows.Review{})
		},
		"Missing out.alerts: EVT-1:2": func(ctx context.Context, tx store.Tx) error {
			return eventsdb.AddCardReview(ctx, tx, "EVT-1", 2, rows.Review{})
		},
	} {
		if err := s.InTx(ctx, add); !errors.Is(err, eventsdb.ErrNotFound) || err.Error() != want {
			t.Errorf("%v, want %s", err, want)
		}
	}
}

func TestReadingsAndFacts(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	addItem(t, s, "ITM-1")
	whole := rows.Reading{
		ReadingID: "OBS-B", EventID: "EVT-1", ItemID: "ITM-1", Link: rows.LinkDenial, PublicAt: ptr(at), CreatedAt: at,
		PublicPrecision: ptr(rows.PrecisionDay), PublicBasis: ptr("Earliest: x"), Freshness: ptr("STALE"), StageAfter: ptr("LIVE"),
		Facts: []rows.Fact{
			{ID: "OBS-B.1", Type: "STATE", State: ptr("LIVE"), Verified: true, Evidence: []rows.Citation{{ItemID: "ITM-1", Quote: "q"}},
				Supersedes: []string{}, ApprovalDependency: &rows.ApprovalDependency{Scope: "EVENT", TokenIDs: []string{}, ClaimIDs: []string{"OBS-0.1"}}},
			{ID: "OBS-B.2", Quote: "second", Evidence: []rows.Citation{}, Supersedes: []string{"OBS-B.1"}},
			{ID: "CLM-OLD", Quote: "converted", Evidence: []rows.Citation{}, Supersedes: []string{}},
		},
		Contradictions: []rows.Contradiction{{Severity: "FATAL", TokenID: ptr("AAVE"), Text: "x", FactIDs: []string{"OBS-B.1"}}},
	}
	second := reading("OBS-A", "EVT-1", "ITM-1", at)
	second.Link = rows.LinkStateUpdate
	addReadings(t, s, whole, second, reading("OBS-0", "EVT-1", "ITM-1", at.Add(time.Second)), reading("OBS-C", "EVT-2", "ITM-1", at))
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	order := ""
	for _, r := range snapshot.Readings {
		order += r.ReadingID + " "
	}
	expect(t, "order of readings", order, "OBS-A OBS-B OBS-0 ")
	same(t, "reading", snapshot.Readings[1], whole)

	for id, want := range map[string]string{
		"OBS-B.2": "EVT-1 second", "CLM-OLD": "EVT-1 converted", "OBS-C.1": "EVT-2 quote of OBS-C",
		"OBS-B.9": "", "OBS-A": "", "CLM-NEW": "", "": "", "OBS-Z.1": "",
	} {
		eventID, fact, found, err := eventsdb.Fact(ctx, s, id)
		must(t, err)
		if got := eventID + " " + fact.Quote; found != (want != "") || found && got != want {
			t.Errorf("%q: %q %v, want %q", id, got, found, want)
		}
	}
	if _, err := eventsdb.Load(ctx, s, "EVT-9"); !errors.Is(err, eventsdb.ErrNotFound) || err.Error() != "Missing evt.events: EVT-9" {
		t.Fatal(err)
	}
}

func TestLockSurvivorFollowsMerges(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3")
	mergeInto(t, s, "EVT-2", "EVT-3")
	mergeInto(t, s, "EVT-1", "EVT-2")
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{"EVT-1", "EVT-2", "EVT-3"} {
			survivor, err := eventsdb.LockSurvivor(ctx, tx, id)
			must(t, err)
			expect(t, "survivor of "+id, survivor.EventID, "EVT-1")
		}
		if _, err := eventsdb.LockSurvivor(ctx, tx, "EVT-9"); !errors.Is(err, eventsdb.ErrNotFound) {
			t.Fatal(err)
		}
		locked, err := eventsdb.Lock(ctx, tx, "EVT-3", "EVT-9", "EVT-1", "EVT-1")
		must(t, err)
		expect(t, "locked events", fmt.Sprintf("%d %s %s", len(locked), locked["EVT-3"].Lifecycle, locked["EVT-1"].Lifecycle), "2 MERGED OPEN")
		locked, err = eventsdb.Lock(ctx, tx)
		expect(t, "nothing to lock", len(locked), 0)
		return err
	})
}
