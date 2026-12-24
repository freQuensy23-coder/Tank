package store_test

import (
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/fault"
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

func TestParity_psycopg_error_names(t *testing.T) {
	kind := func(c golden.Case) (any, error) {
		args, err := record.DecodeRecord(c.Args)
		return fault.KindOf(store.Classify(t.Context(), &pgconn.PgError{Code: record.Str(args, "code")})), err
	}
	golden.Run(t, "testdata/golden/states.jsonl.gz", map[string]func(golden.Case) (any, error){
		"error_class": kind, "error_base": kind,
	}, golden.CompareOptions{})
}
