package items

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func TestParity_content_hash(t *testing.T) {
	golden.Run(t, "testdata/golden/hashes.jsonl.gz", map[string]func(golden.Case) (any, error){
		"content_hash": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return ContentHash(args[0].(record.Record))
		},
	}, golden.CompareOptions{})
}

func TestParity_item_view(t *testing.T) {
	golden.Run(t, "testdata/golden/views.jsonl.gz", map[string]func(golden.Case) (any, error){
		"visible": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			item, err := storedItem(args[2].(record.Record))
			return WithSource(View(item), args[0].(record.Record)), err
		},
		"web_visible": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			item, err := storedItem(record.Record{
				"item_id": "web-00000000000000000000000000000000", "source_id": "WEB", "title": args[1],
				"body": "page text", "url": "https://example.org/page", "observed_at": "2026-12-23T10:11:12.345678Z",
				"meta": record.Record{
					"evidence_kind": args[0], "raw_media_type": "text/plain", "raw_size_bytes": number(len("page text")),
				},
			})
			return WithSource(View(item), nil), err
		},
	}, golden.CompareOptions{})
}

func storedItem(columns record.Record) (rows.Item, error) {
	item := rows.Item{
		ItemID: record.Str(columns, "item_id"), SourceID: record.Str(columns, "source_id"),
		Title: record.StrPtr(columns, "title"), Body: record.StrPtr(columns, "body"), URL: record.StrPtr(columns, "url"),
		Meta: record.Map(columns, "meta"),
	}
	observed, err := timeprec.ParseTime(columns["observed_at"])
	if err != nil {
		return item, err
	}
	item.ObservedAt = observed
	if text := record.Str(columns, "published_precision"); text != "" {
		precision := rows.Precision(text)
		item.PublishedPrecision = &precision
	}
	if columns["published_at"] != nil {
		published, err := timeprec.ParseTime(columns["published_at"])
		if err != nil {
			return item, err
		}
		item.PublishedAt = &published
	}
	return item, nil
}
