package store_test

import (
	"strconv"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func TestParity_lock_identity(t *testing.T) {
	golden.Run(t, "testdata/golden/locks.jsonl.gz", map[string]func(golden.Case) (any, error){
		"lock_id": func(c golden.Case) (any, error) {
			args, err := record.DecodeRecord(c.Args)
			return strconv.FormatInt(store.LockID(record.Str(args, "key")), 10), err
		},
	}, golden.CompareOptions{})
}
