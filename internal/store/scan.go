package store

import (
	"context"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	pageRows  = 1000
	maxFields = 50
)

type records = iter.Seq2[record.Record, error]

func list(ctx context.Context, db DB, c model.Collection, f Filter, limit int) ([]record.Record, error) {
	t, err := open(c)
	if err != nil {
		return nil, err
	}
	if limit < 0 {
		return nil, fault.Value("limit must be nonnegative")
	}
	s := &statement{}
	if t.market {
		err = t.exact(s, f)
	} else {
		err = t.listed(s, f)
	}
	if err != nil {
		return nil, err
	}
	sql := "SELECT " + t.selection("") + " FROM " + t.sql + " WHERE " + s.predicate() + " ORDER BY storage_key LIMIT " + s.arg(limit)
	items, err := t.fetch(ctx, db, sql, s.args, false)
	return documents(items), err
}

func documents(items []item) []record.Record {
	docs := make([]record.Record, len(items))
	for i, item := range items {
		docs[i] = item.doc
	}
	return docs
}

func failed(err error) records {
	return func(yield func(record.Record, error) bool) { yield(nil, err) }
}

func checkFields(fields []string) error {
	if len(fields) == 0 || len(fields) > maxFields {
		return fault.Value("fields must contain1..50 top-level string names")
	}
	return nil
}

func only(doc record.Record, fields []string) record.Record {
	if len(fields) == 0 {
		return doc
	}
	kept := make(record.Record, len(fields))
	for _, field := range fields {
		kept[field] = doc[field]
	}
	return kept
}

func (t *table) projected(s *statement, fields []string, timeField string) string {
	if t.market || len(fields) == 0 {
		return t.selection(timeField)
	}
	document := t.documentColumn(func(name string) bool { return slices.Contains(fields, name) })
	pairs := make([]string, len(fields))
	for i, field := range fields {
		name := s.arg(field) + "::text"
		pairs[i] = name + "," + document + " -> " + name
	}
	selection := "storage_key,jsonb_build_object(" + strings.Join(pairs, ",") + ") AS projection"
	if timeField != "" {
		selection += "," + quote(timeField) + " AS _page_time"
	}
	return selection
}

func keyed(ctx context.Context, db DB, c model.Collection, fields []string, f Filter, batch int) records {
	t, err := open(c)
	if err != nil {
		return failed(err)
	}
	if batch < 1 {
		return failed(fault.Value("batch_size must be positive"))
	}
	return pages(batch, func(after *item) ([]item, error) {
		s := &statement{}
		selection := t.projected(s, fields, "")
		if err := t.exact(s, f); err != nil {
			return nil, err
		}
		if after != nil {
			s.where("storage_key>" + s.arg(after.key))
		}
		sql := "SELECT " + selection + " FROM " + t.sql + " WHERE " + s.predicate() + " ORDER BY storage_key LIMIT " + s.arg(batch)
		return t.fetch(ctx, db, sql, s.args, false)
	}, fields)
}

func all(ctx context.Context, db DB, c model.Collection, f Filter, batch int) records {
	return keyed(ctx, db, c, nil, f, batch)
}

func metadata(ctx context.Context, db DB, c model.Collection, fields []string, f Filter, batch int) records {
	if _, err := open(c); err != nil {
		return failed(err)
	}
	if err := checkFields(fields); err != nil {
		return failed(err)
	}
	return keyed(ctx, db, c, slices.Clone(fields), f, batch)
}

func pages(batch int, next func(after *item) ([]item, error), fields []string) records {
	return func(yield func(record.Record, error) bool) {
		var after *item
		for {
			page, err := next(after)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, item := range page {
				if !yield(only(item.doc, fields), nil) {
					return
				}
			}
			if len(page) < batch {
				return
			}
			after = &page[len(page)-1]
		}
	}
}

func (t *table) bounded(s *statement, field string, start, end *time.Time) {
	s.where(quote(field) + " IS NOT NULL")
	if start != nil {
		s.where(quote(field) + " >= " + s.arg(*start))
	}
	if end != nil {
		s.where(quote(field) + " < " + s.arg(*end))
	}
}

func (t *table) rangePage(ctx context.Context, db DB, q RangeQuery, limit int) ([]item, error) {
	s := &statement{}
	selection := t.projected(s, q.Fields, q.TimeField)
	if err := t.exact(s, q.Filter); err != nil {
		return nil, err
	}
	t.bounded(s, q.TimeField, q.Start, q.End)
	field, comparison, direction := quote(q.TimeField), ">", ""
	if q.Desc {
		comparison, direction = "<", " DESC"
	}
	if q.After != nil {
		s.where("(" + field + ",storage_key) " + comparison + " (" + s.arg(*q.After.Time) + "," + s.arg(q.After.Key) + ")")
	}
	sql := "SELECT " + selection + " FROM " + t.sql + " WHERE " + s.predicate() +
		" ORDER BY " + field + direction + ",storage_key" + direction + " LIMIT " + s.arg(limit)
	return t.fetch(ctx, db, sql, s.args, true)
}

func ranged(c model.Collection, q RangeQuery) (*table, error) {
	t, err := open(c)
	if err != nil {
		return nil, err
	}
	if err := t.timed(q.TimeField); err != nil {
		return nil, err
	}
	if len(q.Fields) > 0 {
		if err := checkFields(q.Fields); err != nil {
			return nil, err
		}
	}
	if q.After != nil && q.After.Time == nil {
		return nil, fault.Value("after requires a non-null timestamp")
	}
	return t, nil
}

func page(ctx context.Context, db DB, c model.Collection, q RangeQuery) ([]Row, error) {
	t, err := ranged(c, q)
	if err != nil {
		return nil, err
	}
	if q.Limit < 1 {
		return nil, fault.Value("limit must be positive")
	}
	items, err := t.rangePage(ctx, db, q, q.Limit)
	if err != nil {
		return nil, err
	}
	found := make([]Row, len(items))
	for i, item := range items {
		found[i] = Row{Key: item.key, Document: only(item.doc, q.Fields), Time: item.at}
	}
	return found, nil
}

func span(ctx context.Context, db DB, c model.Collection, q RangeQuery) records {
	t, err := ranged(c, q)
	if err != nil {
		return failed(err)
	}
	if q.Limit < 0 {
		return failed(fault.Value("limit must be nonnegative"))
	}
	batch := pageRows
	if q.Limit > 0 {
		batch = min(batch, q.Limit)
	}
	unlimited := pages(batch, func(after *item) ([]item, error) {
		step := q
		if after != nil {
			step.After = &Cursor{Time: after.at, Key: after.key}
		}
		return t.rangePage(ctx, db, step, batch)
	}, q.Fields)
	if q.Limit == 0 {
		return unlimited
	}
	return first(unlimited, q.Limit)
}

func first(all records, limit int) records {
	return func(yield func(record.Record, error) bool) {
		taken := 0
		for doc, err := range all {
			taken++
			if !yield(doc, err) || err != nil || taken == limit {
				return
			}
		}
	}
}

func latest(ctx context.Context, db DB, c model.Collection, q RangeQuery) ([]record.Record, error) {
	t, err := ranged(c, q)
	if err != nil {
		return nil, err
	}
	if q.Limit < 0 {
		return nil, fault.Value("limit must be nonnegative")
	}
	if q.Limit == 0 {
		return []record.Record{}, nil
	}
	q.Desc = true
	items, err := t.rangePage(ctx, db, q, q.Limit)
	if err != nil {
		return nil, err
	}
	docs := documents(items)
	for i := range docs {
		docs[i] = only(docs[i], q.Fields)
	}
	return docs, nil
}

func latestBefore(ctx context.Context, db DB, c model.Collection, field string, cutoff time.Time, f Filter) (record.Record, bool, error) {
	docs, err := latest(ctx, db, c, RangeQuery{TimeField: field, End: &cutoff, Filter: f, Limit: 1})
	if err != nil || len(docs) == 0 {
		return nil, false, err
	}
	return docs[0], true, nil
}

func lateArrivals(ctx context.Context, db DB, c model.Collection, q LateQuery) records {
	t, err := open(c)
	if err != nil {
		return failed(err)
	}
	if err := t.timed(q.ArrivalField, q.TimeField); err != nil {
		return failed(err)
	}
	if q.Batch < 0 {
		return failed(fault.Value("batch_size must be positive"))
	}
	batch := q.Batch
	if batch == 0 {
		batch = pageRows
	}
	arrival := quote(q.ArrivalField)
	return pages(batch, func(after *item) ([]item, error) {
		s := &statement{}
		if err := t.exact(s, q.Filter); err != nil {
			return nil, err
		}
		s.where(arrival + " IS NOT NULL")
		s.where(quote(q.TimeField) + " <= " + s.arg(q.TimeEnd))
		if !q.Since.IsZero() {
			s.where(arrival + " >= " + s.arg(q.Since))
		}
		if !q.End.IsZero() {
			s.where(arrival + " < " + s.arg(q.End))
		}
		if after != nil {
			s.where("(" + arrival + ",storage_key) > (" + s.arg(*after.at) + "," + s.arg(after.key) + ")")
		}
		sql := "SELECT " + t.selection(q.ArrivalField) + " FROM " + t.sql + " WHERE " + s.predicate() +
			" ORDER BY " + arrival + ",storage_key LIMIT " + s.arg(batch)
		return t.fetch(ctx, db, sql, s.args, true)
	}, nil)
}
