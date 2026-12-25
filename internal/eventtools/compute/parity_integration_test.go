//go:build integration

package compute_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func retired() []string {
	return []string{"market-outside", "market-mentioned", "market-of-material", "market-of-a-call"}
}

func asPlayed(w *scenario.World, step []any) record.Record {
	w.T.Helper()
	w.Market.Captured, w.Truth.Fresh = []string{}, map[string]record.Record{}
	truths, _ := step[2].(record.Record)
	for token := range truths {
		w.Truth.Fresh[token] = record.Map(truths, token)
	}
	shown := w.Dispatch("get_market_truth", step[1])
	if shown.Status != rows.ToolOK {
		return record.Record{"captured": w.Market.Captured, "refused": shown.Text}
	}
	folder, files := filepath.Join(w.Folder, "workspace", "market_truth"), record.Record{}
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.T.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		scenario.Must(w.T, err)
		files[entry.Name()] = string(content)
	}
	scenario.Must(w.T, os.RemoveAll(folder))
	return record.Record{"captured": w.Market.Captured, "text": shown.Text, "files": files}
}

func opened(value any) any {
	switch value := value.(type) {
	case record.Record:
		for name, child := range value {
			text, isText := child.(string)
			if isText && strings.HasPrefix(text, "{") {
				decoded, err := record.Decode([]byte(text))
				if err == nil {
					value[name] = settled(decoded)
				}
				continue
			}
			value[name] = opened(child)
		}
	case []any:
		for i, child := range value {
			value[i] = opened(child)
		}
	}
	return value
}

func settled(value any) any {
	switch value := value.(type) {
	case record.Record:
		for name, child := range value {
			if strings.Contains(name+"_", "_prec_") || name == "least_repriced_edge" {
				delete(value, name)
				continue
			}
			settled(child)
		}
	case []any:
		for _, child := range value {
			settled(child)
		}
	}
	return value
}

func canonical(t *testing.T, value any) json.RawMessage {
	t.Helper()
	text, err := record.Canonical(value)
	scenario.Must(t, err)
	decoded, err := record.Decode([]byte(text))
	scenario.Must(t, err)
	text, err = record.Canonical(opened(decoded))
	scenario.Must(t, err)
	return json.RawMessage(text)
}

func TestParity_get_market_truth(t *testing.T) {
	w := scenario.New(t)
	for _, c := range golden.Load(t, "testdata/golden/markets.jsonl.gz") {
		if slices.Contains(retired(), c.Name) {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			w.T = t
			args, err := record.Decode(c.Args)
			scenario.Must(t, err)
			out, err := record.Decode(c.Out)
			scenario.Must(t, err)
			given := args.([]any)
			w.Reset()
			w.Build(given[0].(record.Record))
			for n, value := range given[1].([]any) {
				step := value.([]any)
				switch step[0] {
				case "wait":
					seconds, _ := record.Float(record.Record{"s": step[1]}, "s")
					w.Wait(seconds)
				case "market":
					if problem := golden.Diff(canonical(t, out.([]any)[n]), canonical(t, asPlayed(w, step)), golden.CompareOptions{}); problem != "" {
						t.Fatalf("step %d\n%s", n, problem)
					}
				}
			}
		})
	}
}
