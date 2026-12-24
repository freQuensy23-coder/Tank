package read

import (
	"cmp"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	unlocksShown  = 14
	unlockDays    = 14
	unlockWindow  = unlockDays * 24 * time.Hour
	noLabel       = "unlabelled"
	potentialNote = "Unlocks are potential supply, never a sale."
)

type schedule []record.Record

type bucket struct {
	count int
	qty   pydec.Dec
}

type side struct {
	near      bucket
	nearest   any
	nearestAt time.Time
}

type unlockLabel struct {
	name       string
	kind       any
	count      int
	missing    int
	past, next side
}

func labelOf(row record.Record) string {
	if !record.Truthy(row["label"]) {
		return noLabel
	}
	return record.PyStr(row["label"])
}

func distance(a, b time.Time) time.Duration { return a.Sub(b).Abs() }

func (s schedule) summary(cutoff time.Time) (record.Record, error) {
	labels := map[string]*unlockLabel{}
	for _, row := range s {
		name := labelOf(row)
		label := labels[name]
		if label == nil {
			label = &unlockLabel{name: name, kind: row["kind"]}
			labels[name] = label
		}
		if err := label.add(row, cutoff); err != nil {
			return nil, err
		}
	}
	ordered := make([]*unlockLabel, 0, len(labels))
	for _, label := range labels {
		ordered = append(ordered, label)
	}
	slices.SortFunc(ordered, func(a, b *unlockLabel) int { return cmp.Compare(a.name, b.name) })
	shown := make([]any, len(ordered))
	for i, label := range ordered {
		shown[i] = label.view()
	}
	return record.Record{
		"analysis_cutoff": timeprec.ISO(cutoff), "window_days": unlockDays, "count": len(s),
		"rows_shown": min(len(s), unlocksShown), "by_label": shown, "note": potentialNote,
	}, nil
}

func (l *unlockLabel) add(row record.Record, cutoff time.Time) error {
	l.count++
	if !record.Truthy(row["date"]) {
		return nil
	}
	date, err := timeprec.ParseTime(row["date"])
	if err != nil {
		return err
	}
	to := &l.next
	if date.Before(cutoff) {
		to = &l.past
	}
	var shown any
	if row["qty"] != nil {
		shown = record.PyStr(row["qty"])
	}
	if distance(date, cutoff) <= unlockWindow {
		to.near.count++
		if shown == nil {
			l.missing++
		} else {
			qty, err := pydec.Parse(shown.(string))
			if err != nil {
				return err
			}
			to.near.qty = pydec.Add(to.near.qty, qty, pydec.DefaultPrec)
		}
	}
	if to.nearest == nil || distance(date, cutoff) < distance(to.nearestAt, cutoff) {
		to.nearest, to.nearestAt = record.Record{"date": timeprec.ISO(date), "qty": shown}, date
	}
	return nil
}

func (l *unlockLabel) view() record.Record {
	total := func(b bucket) record.Record { return record.Record{"count": b.count, "qty": b.qty.String()} }
	return record.Record{
		"label": l.name, "kind": l.kind, "count": l.count, "past_14d": total(l.past.near), "upcoming_14d": total(l.next.near),
		"nearest_past": l.past.nearest, "nearest_upcoming": l.next.nearest, "qty_missing": l.missing,
	}
}

func (s schedule) around(cutoff time.Time) ([]any, error) {
	type unlock struct {
		row record.Record
		at  time.Time
	}
	var dated []unlock
	var undated []record.Record
	for _, row := range s {
		view := record.CloneRecord(row)
		if !record.Truthy(row["date"]) {
			view["relative_to_cutoff"] = nil
			undated = append(undated, view)
			continue
		}
		date, err := timeprec.ParseTime(row["date"])
		if err != nil {
			return nil, err
		}
		view["relative_to_cutoff"] = "UPCOMING"
		if date.Before(cutoff) {
			view["relative_to_cutoff"] = "PAST"
		}
		dated = append(dated, unlock{view, date})
	}
	slices.SortStableFunc(dated, func(a, b unlock) int {
		return cmp.Compare(distance(a.at, cutoff), distance(b.at, cutoff))
	})
	dated = dated[:min(len(dated), unlocksShown)]
	slices.SortStableFunc(dated, func(a, b unlock) int {
		return cmp.Compare(record.PyStr(a.row["date"]), record.PyStr(b.row["date"]))
	})
	shown := []any{}
	for _, row := range dated {
		shown = append(shown, row.row)
	}
	for _, row := range undated[:min(len(undated), unlocksShown-len(shown))] {
		shown = append(shown, row)
	}
	return shown, nil
}
