package store

import (
	"context"
	"iter"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (s *Store) Get(ctx context.Context, c model.Collection, key string) (record.Record, error) {
	return get(ctx, s, c, key)
}

func (s *Store) Find(ctx context.Context, c model.Collection, key string) (record.Record, bool, error) {
	return find(ctx, s, c, key)
}

func (s *Store) Put(ctx context.Context, c model.Collection, key string, r record.Record, opts ...PutOption) (record.Record, error) {
	return put(ctx, s, c, key, r, opts)
}

func (s *Store) Delete(ctx context.Context, c model.Collection, key string) error {
	return remove(ctx, s, c, key)
}

func (s *Store) List(ctx context.Context, c model.Collection, f Filter, limit int) ([]record.Record, error) {
	return list(ctx, s, c, f, limit)
}

func (s *Store) All(ctx context.Context, c model.Collection, f Filter, batch int) iter.Seq2[record.Record, error] {
	return all(ctx, s, c, f, batch)
}

func (s *Store) Metadata(ctx context.Context, c model.Collection, fields []string, f Filter, batch int) iter.Seq2[record.Record, error] {
	return metadata(ctx, s, c, fields, f, batch)
}

func (s *Store) Page(ctx context.Context, c model.Collection, q RangeQuery) ([]Row, error) {
	return page(ctx, s, c, q)
}

func (s *Store) Range(ctx context.Context, c model.Collection, q RangeQuery) iter.Seq2[record.Record, error] {
	return span(ctx, s, c, q)
}

func (s *Store) Latest(ctx context.Context, c model.Collection, q RangeQuery) ([]record.Record, error) {
	return latest(ctx, s, c, q)
}

func (s *Store) LatestBefore(ctx context.Context, c model.Collection, field string, cutoff time.Time, f Filter) (record.Record, bool, error) {
	return latestBefore(ctx, s, c, field, cutoff, f)
}

func (s *Store) LateArrivals(ctx context.Context, c model.Collection, q LateQuery) iter.Seq2[record.Record, error] {
	return lateArrivals(ctx, s, c, q)
}

func (l *level) Get(ctx context.Context, c model.Collection, key string) (record.Record, error) {
	return get(ctx, l, c, key)
}

func (l *level) Find(ctx context.Context, c model.Collection, key string) (record.Record, bool, error) {
	return find(ctx, l, c, key)
}

func (l *level) Put(ctx context.Context, c model.Collection, key string, r record.Record, opts ...PutOption) (record.Record, error) {
	return put(ctx, l, c, key, r, opts)
}

func (l *level) Delete(ctx context.Context, c model.Collection, key string) error {
	return remove(ctx, l, c, key)
}

func (l *level) List(ctx context.Context, c model.Collection, f Filter, limit int) ([]record.Record, error) {
	return list(ctx, l, c, f, limit)
}

func (l *level) All(ctx context.Context, c model.Collection, f Filter, batch int) iter.Seq2[record.Record, error] {
	return all(ctx, l, c, f, batch)
}

func (l *level) Metadata(ctx context.Context, c model.Collection, fields []string, f Filter, batch int) iter.Seq2[record.Record, error] {
	return metadata(ctx, l, c, fields, f, batch)
}

func (l *level) Page(ctx context.Context, c model.Collection, q RangeQuery) ([]Row, error) {
	return page(ctx, l, c, q)
}

func (l *level) Range(ctx context.Context, c model.Collection, q RangeQuery) iter.Seq2[record.Record, error] {
	return span(ctx, l, c, q)
}

func (l *level) Latest(ctx context.Context, c model.Collection, q RangeQuery) ([]record.Record, error) {
	return latest(ctx, l, c, q)
}

func (l *level) LatestBefore(ctx context.Context, c model.Collection, field string, cutoff time.Time, f Filter) (record.Record, bool, error) {
	return latestBefore(ctx, l, c, field, cutoff, f)
}

func (l *level) LateArrivals(ctx context.Context, c model.Collection, q LateQuery) iter.Seq2[record.Record, error] {
	return lateArrivals(ctx, l, c, q)
}
