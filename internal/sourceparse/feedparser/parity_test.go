package feedparser

import (
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func TestParity_parse(t *testing.T) {
	replay(t, "documents")
}

func TestParity_damaged_documents(t *testing.T) {
	replay(t, "damaged")
}

func replay(t *testing.T, name string) {
	t.Helper()
	golden.Run(t, filepath.Join("testdata", "golden", name+".jsonl.gz"),
		map[string]func(golden.Case) (any, error){
			"document": func(c golden.Case) (any, error) {
				args, err := golden.Args(c)
				if err != nil {
					return nil, err
				}
				feed, err := Parse(args[0].([]byte))
				if err != nil {
					return nil, err
				}
				return record.Record{"version": feed.Version, "problem": feed.Problem, "entries": feed.Entries}, nil
			},
		}, golden.CompareOptions{})
}
