//go:build integration

package compute_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func played(w *scenario.World, given []any) any {
	w.T.Helper()
	seconds, _ := record.Float(record.Record{"wait": given[0]}, "wait")
	w.Clock.Advance(time.Duration(seconds * float64(time.Second)))
	w.Market.Captured, w.Truth.Fresh = []string{}, map[string]record.Record{}
	truths := given[2].(record.Record)
	for token := range truths {
		w.Truth.Fresh[token] = record.Map(truths, token)
	}
	result := w.Dispatch("get_market_truth", given[1])
	shown, err := record.Decode([]byte(result.Text))
	scenario.Must(w.T, err)
	if result.Status != rows.ToolOK {
		return record.Record{"captured": w.Market.Captured, "refused": shown}
	}
	return record.Record{"captured": w.Market.Captured, "shown": shown, "files": written(w)}
}

func written(w *scenario.World) record.Record {
	w.T.Helper()
	folder, files := filepath.Join(w.Folder, "workspace", "market_truth"), record.Record{}
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.T.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		scenario.Must(w.T, err)
		files[entry.Name()], err = record.Decode(content)
		scenario.Must(w.T, err)
	}
	scenario.Must(w.T, os.RemoveAll(folder))
	return files
}

func TestParity_get_market_truth(t *testing.T) {
	w := scenario.New(t)
	for _, c := range golden.Load(t, "testdata/golden/markets.jsonl.gz") {
		t.Run(c.Name, func(t *testing.T) {
			w.T = t
			args, err := record.Decode(c.Args)
			scenario.Must(t, err)
			w.Reset()
			if problem := golden.Diff(c.Out, played(w, args.([]any)), golden.CompareOptions{}); problem != "" {
				t.Fatal(problem)
			}
		})
	}
}
