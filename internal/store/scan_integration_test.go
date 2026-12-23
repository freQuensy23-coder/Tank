//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func events(t *testing.T, s *store.Store, prefix string, count int, at func(n int) time.Time) {
	t.Helper()
	for n := range count {
		key := fmt.Sprintf("%s:%d", prefix, n)
		lifecycle := "TRACKED"
		if n%2 == 1 {
			lifecycle = "CLOSED"
		}
		put(t, s, model.Events, key, record.Record{
			"event_id": key, "scan": prefix, "lifecycle": lifecycle, "known_to_us_at": iso(at(n)),
		})
	}
}

func TestPort_uncapped_keyset_and_latest_outside_first_page(t *testing.T) {
	s, ctx, at := testkit.Postgres(t), testkit.Context(t), now()
	events(t, s, "scan", 9, func(n int) time.Time { return at.Add(time.Duration(n) * time.Second) })
	events(t, s, "other", 1, func(int) time.Time { return at.Add(time.Hour) })
	for _, batch := range []int{1, 2, 3, 9, 100} {
		keys := column(collect(t, s.All(ctx, model.Events, store.Filter{"scan": "scan"}, batch)), "event_id")
		if len(keys) != 9 || !slices.IsSorted(keys) || len(slices.Compact(keys)) != 9 {
			t.Fatalf("batch %d: %v", batch, keys)
		}
	}
	if tracked := collect(t, s.All(ctx, model.Events, store.Filter{"scan": "scan", "lifecycle": "TRACKED"}, 2)); len(tracked) != 5 {
		t.Fatalf("%d tracked", len(tracked))
	}
	query := store.RangeQuery{TimeField: "known_to_us_at", Filter: store.Filter{"scan": "scan"}, Limit: 2}
	latest, err := s.Latest(ctx, model.Events, query)
	must(t, err)
	same(t, column(latest, "event_id"), []string{"scan:8", "scan:7"})
	end := at.Add(7 * time.Second)
	query.End, query.Fields = &end, []string{"event_id"}
	bounded, err := s.Latest(ctx, model.Events, query)
	must(t, err)
	same(t, []any{bounded[0], bounded[1]}, []any{record.Record{"event_id": "scan:6"}, record.Record{"event_id": "scan:5"}})
	query.Limit = 0
	none, err := s.Latest(ctx, model.Events, query)
	if err != nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
	_, err = gather(s.All(ctx, model.Events, nil, 0))
	refused(t, err, fault.ValueError, "batch_size must be positive")
}

func TestPort_indexed_range_pages_equal_timestamps_exclusive_end(t *testing.T) {
	s, ctx, at := testkit.Postgres(t), testkit.Context(t), now()
	events(t, s, "same", 9, func(int) time.Time { return at })
	events(t, s, "later", 1, func(int) time.Time { return at.Add(time.Second) })
	end := at.Add(time.Second)
	query := store.RangeQuery{TimeField: "known_to_us_at", Start: &at, End: &end}
	ascending := column(collect(t, s.Range(ctx, model.Events, query)), "event_id")
	if len(ascending) != 9 || !slices.IsSorted(ascending) {
		t.Fatal(ascending)
	}
	query.Desc = true
	descending := column(collect(t, s.Range(ctx, model.Events, query)), "event_id")
	slices.Reverse(descending)
	same(t, descending, ascending)
	query.Limit = 4
	if capped := collect(t, s.Range(ctx, model.Events, query)); len(capped) != 4 {
		t.Fatalf("%d rows", len(capped))
	}
	query.Desc, query.Limit = false, 2
	var paged []string
	for {
		rows, err := s.Page(ctx, model.Events, query)
		must(t, err)
		for _, row := range rows {
			if row.Time == nil || !row.Time.Equal(at) || row.Document["event_id"] != row.Key {
				t.Fatalf("row %+v", row)
			}
			paged = append(paged, row.Key)
		}
		if len(rows) < 2 {
			break
		}
		query.After = &store.Cursor{Time: rows[1].Time, Key: rows[1].Key}
	}
	same(t, paged, ascending)
	total := collect(t, s.Range(ctx, model.Events, store.RangeQuery{TimeField: "known_to_us_at"}))
	if len(total) != 10 {
		t.Fatalf("%d rows without bounds", len(total))
	}
}

func TestRangeRequestsAreChecked(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	for _, check := range []struct {
		query store.RangeQuery
		text  string
	}{
		{store.RangeQuery{TimeField: "no_such_field", Limit: 1}, "evt.events.no_such_field is not a typed timestamp column"},
		{store.RangeQuery{TimeField: "event_id", Limit: 1}, "evt.events.event_id is not a typed timestamp column"},
		{store.RangeQuery{TimeField: "public_at"}, "limit must be positive"},
		{store.RangeQuery{TimeField: "public_at", Limit: 1, After: &store.Cursor{Key: "k"}}, "after requires a non-null timestamp"},
		{store.RangeQuery{TimeField: "public_at", Limit: 1, Fields: make([]string, 51)}, "fields must contain1..50 top-level string names"},
	} {
		_, err := s.Page(ctx, model.Events, check.query)
		refused(t, err, fault.ValueError, check.text)
	}
	_, err := gather(s.Range(ctx, model.Events, store.RangeQuery{TimeField: "nope"}))
	refused(t, err, fault.ValueError, "evt.events.nope is not a typed timestamp column")
	_, err = gather(s.Metadata(ctx, model.Events, nil, nil, 10))
	refused(t, err, fault.ValueError, "fields must contain1..50 top-level string names")
}

func TestPort_latest_before_strict_cutoff_and_control_records(t *testing.T) {
	s, ctx, at := testkit.Postgres(t), testkit.Context(t), now()
	events(t, s, "e", 4, func(n int) time.Time { return at.Add(time.Duration(n-2) * time.Second) })
	filter := store.Filter{"scan": "e"}
	row, found, err := s.LatestBefore(ctx, model.Events, "known_to_us_at", at, filter)
	must(t, err)
	if !found || row["event_id"] != "e:1" {
		t.Fatalf("found=%v row=%v", found, row["event_id"])
	}
	_, found, err = s.LatestBefore(ctx, model.Events, "known_to_us_at", at.Add(-10*time.Second), filter)
	if err != nil || found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	put(t, s, model.BackfillRuns, "b", record.Record{
		"backfill_id": "b", "status": "PENDING", "anchor": iso(at), "result": record.Record{"instruments": []any{}},
	})
	same(t, get(t, s, model.BackfillRuns, "b")["result"], record.Record{"instruments": []any{}})
}

func TestPort_late_arrivals_use_availability_not_original_receipt(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	arrival := now()
	cutoff := arrival.Add(-2 * time.Hour)
	unlock := func(key string, at time.Time, recorded any) {
		put(t, s, model.Unlocks, key, record.Record{
			"token_id": "late", "date": iso(at), "received_ts": iso(cutoff.Add(-time.Hour)), "recorded_at": recorded, "qty": "1.234567890123456789",
		})
	}
	for n := range 7 {
		unlock(fmt.Sprintf("late:%d", n), cutoff.Add(-time.Duration(n)*time.Second), iso(arrival))
	}
	unlock("late:future", cutoff.Add(time.Microsecond), iso(arrival))
	unlock("late:legacy", cutoff, nil)
	unlock("late:end", cutoff, iso(arrival.Add(time.Second)))
	query := store.LateQuery{
		ArrivalField: "recorded_at", TimeField: "date", Since: arrival, End: arrival.Add(time.Second),
		TimeEnd: cutoff, Filter: store.Filter{"token_id": "late"},
	}
	var first []record.Record
	for _, batch := range []int{2, 3, 0} {
		query.Batch = batch
		found := collect(t, s.LateArrivals(ctx, model.Unlocks, query))
		if len(found) != 7 || found[0]["qty"] != "1.234567890123456789" || found[0]["date"] != iso(cutoff) {
			t.Fatalf("batch %d: %v", batch, found)
		}
		if first != nil {
			same(t, column(found, "date"), column(first, "date"))
		}
		first = found
	}
	query.Batch = -1
	_, err := gather(s.LateArrivals(ctx, model.Unlocks, query))
	refused(t, err, fault.ValueError, "batch_size must be positive")
}
