package store_test

import (
	"strconv"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func collectionCase(c golden.Case) (model.Collection, record.Record, error) {
	args, err := record.DecodeRecord(c.Args)
	return model.Collection(record.Str(args, "collection")), record.Map(args, "record"), err
}

func TestParity_lock_identity(t *testing.T) {
	golden.Run(t, "testdata/golden/locks.jsonl.gz", map[string]func(golden.Case) (any, error){
		"lock_id": func(c golden.Case) (any, error) {
			args, err := record.DecodeRecord(c.Args)
			return strconv.FormatInt(store.LockID(record.Str(args, "key")), 10), err
		},
	}, golden.CompareOptions{})
}

func TestParity_projection(t *testing.T) {
	golden.Run(t, "testdata/golden/projection.jsonl.gz", map[string]func(golden.Case) (any, error){
		"project": func(c golden.Case) (any, error) {
			collection, doc, err := collectionCase(c)
			if err != nil {
				return nil, err
			}
			row, err := store.Project(collection, doc)
			if err != nil {
				return nil, err
			}
			return record.Jsonable(row)
		},
	}, golden.CompareOptions{})
}

func TestParity_market_encode(t *testing.T) {
	golden.Run(t, "testdata/golden/market.jsonl.gz", map[string]func(golden.Case) (any, error){
		"market_row": func(c golden.Case) (any, error) {
			collection, doc, err := collectionCase(c)
			if err != nil {
				return nil, err
			}
			row, digest, err := store.MarketRow(collection, doc)
			if err != nil {
				return nil, err
			}
			plain, err := record.Jsonable(row)
			return record.Record{"row": plain, "fingerprint": digest}, err
		},
	}, golden.CompareOptions{})
}
