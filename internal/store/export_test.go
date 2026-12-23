package store

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var (
	ListOn         = list
	AllOn          = all
	MetadataOn     = metadata
	RangeOn        = span
	LatestBeforeOn = latestBefore
)

func (s *Store) MigrateTo(ctx context.Context, target string) error { return s.migrateTo(ctx, target) }

func Project(c model.Collection, doc record.Record) (record.Record, error) {
	t, err := open(c)
	if err != nil {
		return nil, err
	}
	values, err := t.project(doc)
	if err != nil {
		return nil, err
	}
	row := make(record.Record, len(t.spec.Columns))
	for _, column := range t.spec.Columns {
		row[column.Name] = values[column.Name]
	}
	return row, nil
}

func MarketRow(c model.Collection, doc record.Record) (record.Record, string, error) {
	t, err := open(c)
	if err != nil {
		return nil, "", err
	}
	row, err := t.encodeMarket(doc)
	if err != nil {
		return nil, "", err
	}
	digest, err := fingerprint(row)
	return row, digest, err
}
