package restparity

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

func vectorKey(row marketdata.Row, value map[string]any) string {
	switch r := row.(type) {
	case marketdata.Kline:
		return "kline|" + r.InstrumentID + "|" + r.OpenTime.Format("2006-01-02T15:04:05Z")
	case marketdata.Reading:
		return string(r.Metric) + "|" + r.InstrumentID + "|" + value["ts"].(string) + "|" + string(r.Source)
	}
	return row.Key()
}

func polled(t *testing.T, fixture string) (map[string]any, error) {
	payload, err := Load(testutil.Path("rest", fixture+".json.gz"))
	if err != nil {
		return nil, err
	}
	out, err := Run(testkit.Context(t), payload)
	if err != nil {
		return nil, err
	}
	rows := map[string][]any{}
	for _, row := range out.Rows {
		value, err := parity.Wire(row)
		if err != nil {
			return nil, err
		}
		if reading, ok := row.(marketdata.Reading); ok && reading.Metric == marketdata.FundingEstimate {
			delete(value, "funding_time")
		}
		key := vectorKey(row, value)
		if known := rows[key]; len(known) == 0 || !reflect.DeepEqual(known[len(known)-1], any(value)) {
			rows[key] = append(known, value)
		}
	}
	for _, gap := range out.Errors {
		if gap[1] != "FUNDING_INTERVAL" {
			gap[2] = nil
		}
	}
	return map[string]any{"rows": rows, "gaps": out.Errors}, nil
}

func TestParity_RecordedPollsGiveTheSameRowsAndGaps(t *testing.T) {
	golden.Run(t, "testdata/golden/polls.jsonl.gz", map[string]func(golden.Case) (any, error){
		"polled_rows": func(c golden.Case) (any, error) {
			var fixture []string
			if err := json.Unmarshal(c.Args, &fixture); err != nil {
				return nil, err
			}
			return polled(t, fixture[0])
		},
	}, golden.CompareOptions{})
}

func TestParity_RecordedPollsGiveTheSameTrades(t *testing.T) {
	paths, err := filepath.Glob(testutil.Path("rest", "*.json.gz"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(strings.TrimSuffix(name, ".json.gz"), func(t *testing.T) {
			payload, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := Run(testkit.Context(t), payload)
			if err != nil {
				t.Fatal(err)
			}
			var want struct{ Trades []string }
			testutil.Decode(t, &want, "parity", "rest-"+name)
			if len(out.Trades) != len(want.Trades) {
				t.Fatalf("%d trades, want %d", len(out.Trades), len(want.Trades))
			}
			for i, trade := range out.Trades {
				if pyjson.SHA256(trade) != want.Trades[i] {
					t.Fatalf("trade %d differs: %v", i, trade)
				}
			}
		})
	}
}

func TestARequestWithoutARecordedAnswerIsAGap(t *testing.T) {
	payload, err := Load(testutil.Path("rest", "coinbase-spot.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	payload.Exchanges = nil
	out, err := Run(testkit.Context(t), payload)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, gap := range out.Errors {
		kinds[pyval.Str(gap[1])] = true
	}
	if len(out.Rows) != 0 || !kinds["KLINES"] || !kinds["TICKER"] {
		t.Fatalf("%d rows, gaps %v", len(out.Rows), out.Errors)
	}
}
