package books_test

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestParity_OrderBookSummary(t *testing.T) {
	golden.Run(t, "testdata/golden/summaries.jsonl.gz", map[string]func(golden.Case) (any, error){
		"summary": func(c golden.Case) (any, error) {
			inst, args, err := parity.VectorArgs(c.Args)
			if err != nil {
				return nil, err
			}
			book := books.New(inst, still{}, testkit.Now)
			if err := book.Snapshot(pyval.List(args[0]), pyval.List(args[1]), 1, args[2], nil, ""); err != nil {
				return nil, parity.PythonError(err)
			}
			return parity.VectorResult(book.Summary())
		},
	}, golden.CompareOptions{})
}
