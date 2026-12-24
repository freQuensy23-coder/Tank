package parity

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

func replay(t *testing.T, fixture string) *Output {
	t.Helper()
	frames, err := Load(testutil.Path("frames", fixture+".jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(frames)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParity_RecordedFramesGiveTheSameTradesErrorsAndWatermarks(t *testing.T) {
	paths, err := filepath.Glob(testutil.Path("frames", "*.jsonl.gz"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".jsonl.gz")
		t.Run(name, func(t *testing.T) {
			out := replay(t, name)
			var want map[string]any
			testutil.Decode(t, &want, "parity", name+".json.gz")
			trades := make([]any, len(out.Trades))
			for i, trade := range out.Trades {
				trades[i] = pyjson.SHA256(trade)
			}
			got, err := object(pyjson.MustDumps(map[string]any{"trades": trades, "errors": asAny(out.Errors), "watermarks": out.Watermarks}, false))
			if err != nil {
				t.Fatal(err)
			}
			for section, value := range got {
				if !reflect.DeepEqual(value, want[section]) {
					t.Errorf("%s differ:\n got %v\nwant %v", section, value, want[section])
				}
			}
		})
	}
}

func asAny(rows [][]any) []any {
	found := make([]any, len(rows))
	for i, row := range rows {
		found[i] = row
	}
	return found
}

func vectorKey(row marketdata.Row) string {
	switch r := row.(type) {
	case marketdata.Book:
		return "book|" + r.InstrumentID + "|" + pytime.ISO(r.ExchangeTS)
	case marketdata.Reading:
		kind := string(r.Metric)
		switch r.Metric {
		case marketdata.OI:
			kind = "oi"
		case marketdata.FundingSettled:
			kind = "funding|SETTLED"
		case marketdata.FundingEstimate:
			kind = "funding|CURRENT_ESTIMATE"
		}
		return kind + "|" + r.InstrumentID + "|" + pytime.ISO(r.TS)
	}
	return row.Key()
}

func grouped(rows []marketdata.Row) (map[string][]any, error) {
	found := map[string][]any{}
	for _, row := range rows {
		value, err := Wire(row)
		if err != nil {
			return nil, err
		}
		if reading, ok := row.(marketdata.Reading); ok && reading.Metric == marketdata.FundingEstimate {
			delete(value, "funding_time")
		}
		key := vectorKey(row)
		if known := found[key]; len(known) == 0 || !reflect.DeepEqual(known[len(known)-1], any(value)) {
			found[key] = append(known, value)
		}
	}
	return found, nil
}

func onlyListedLevels(want json.RawMessage, rows map[string][]any) error {
	listed, err := object(want)
	if err != nil {
		return err
	}
	expected, _ := listed["rows"].(map[string]any)
	for key, versions := range rows {
		known, _ := expected[key].([]any)
		for i, version := range versions {
			row := version.(map[string]any)
			steps, ok := row["ask_impact"].([]any)
			if !ok || i >= len(known) {
				continue
			}
			partial, _ := known[i].(map[string]any)["ask_impact"].([]any)
			row["ask_impact"] = steps[:min(len(partial), len(steps))]
		}
	}
	return nil
}

func TestParity_RecordedFramesGiveTheSameRowsAndBars(t *testing.T) {
	golden.Run(t, "testdata/golden/frames.jsonl.gz", map[string]func(golden.Case) (any, error){
		"frame_rows": func(c golden.Case) (any, error) {
			var fixture []string
			if err := json.Unmarshal(c.Args, &fixture); err != nil {
				return nil, err
			}
			out := replay(t, fixture[0])
			rows, err := grouped(out.Rows)
			if err != nil {
				return nil, err
			}
			if err := onlyListedLevels(c.Out, rows); err != nil {
				return nil, err
			}
			bars := make([]any, len(out.Bars))
			for i, bar := range out.Bars {
				if bars[i], err = Wire(bar); err != nil {
					return nil, err
				}
			}
			return map[string]any{"rows": rows, "bars": bars}, nil
		},
	}, golden.CompareOptions{})
}

func TestVectorArgsReadsTheInstrument(t *testing.T) {
	inst, args, err := VectorArgs(json.RawMessage(`[{"instrument_id":"okx:spot:A","venue":"okx","market_type":"SPOT"},"x"]`))
	if err != nil || inst.Key() != (&venue.Instrument{Venue: "okx", MarketType: "SPOT"}).Key() || len(args) != 1 {
		t.Fatalf("got %v %v %v", inst, args, err)
	}
	if _, _, err := VectorArgs(json.RawMessage(`[]`)); err == nil {
		t.Fatal("empty arguments were accepted")
	}
}
