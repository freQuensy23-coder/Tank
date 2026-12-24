package replay

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type vector func(args []any) (any, error)

func parity(t *testing.T, file string, functions map[string]vector) {
	t.Helper()
	run := map[string]func(golden.Case) (any, error){}
	for name, function := range functions {
		run[name] = func(c golden.Case) (any, error) {
			decoded, err := record.Decode(c.Args)
			if err != nil {
				return nil, err
			}
			return function(decoded.([]any))
		}
	}
	golden.Run(t, "testdata/golden/"+file, run, golden.CompareOptions{})
}

func parsed(value any) time.Time {
	at, err := timeprec.ParseTime(value)
	if err != nil {
		panic(err)
	}
	return at
}

func bounds() []string {
	return []string{
		"2020-03-01T09:59:59Z", "2020-03-01T10:00:00Z", "2020-03-01T12:00:00Z", "2020-03-01T12:01:00Z",
		"2020-03-01T12:01:05Z", "2020-03-01T12:29:59.999999Z", "2020-03-01T12:30:00Z",
	}
}

func empty(assembled any) *Case {
	c := &Case{cutoff: parsed("2020-03-01T12:30:00Z")}
	if assembled != nil {
		at := parsed(assembled)
		c.assembled = &at
	}
	return c
}

func (c *Case) seen(exclusive bool) any {
	mode := c.EvidenceMode()
	if exclusive {
		c.fixture = &fixture{cutoffPolicy: exclusiveMinuteEnd}
	}
	visible := []any{}
	for _, bound := range bounds() {
		visible = append(visible, len(c.VisibleMarket(parsed(bound)))+len(c.VisibleSupply(parsed(bound))) > 0)
	}
	return record.Record{"mode": mode, "visible": visible}
}

func marketRow(series string, at any) record.Record {
	row := record.Record{
		"instrument_id": "binance:spot:AAVEUSDT", "o": "1", "h": "1", "l": "1", "c": "1", "volume_native": "1",
		"volume_usd": "1", "complete": true, "source": "REST",
	}
	if series == "SUPPLY" {
		row = record.Record{"token_id": "AAVE", "kind": "SUPPLY", "chain": "", "available": true, "payload": record.Record{}}
	}
	for _, kind := range []string{"KLINE", "FLOW_BAR", "BOOK", "LIQUIDATION"} {
		if found, _ := seriesOf(kind); kind == series {
			row[found.time] = at
		}
	}
	if series == "SUPPLY" {
		row["ts"] = at
	}
	return row
}

func TestParity_load_inputs(t *testing.T) {
	parity(t, "refusals.jsonl.gz", map[string]vector{
		"contaminated": func(args []any) (any, error) { return nil, contaminated(args[0].(record.Record)) },
		"observations": func(args []any) (any, error) { return nil, lateObservation(args[0], parsed(args[1]), false) },
	})
}

func TestParity_record_visible(t *testing.T) {
	parity(t, "rows.jsonl.gz", map[string]vector{
		"row": func(args []any) (any, error) {
			c, series := empty(args[3]), args[0].(string)
			entry := record.Record{"series": series, "known_at": args[2], "row": marketRow(series, args[1])}
			list, read := "market", c.readMarket
			if series == "SUPPLY" {
				list, read = "supply", c.readSupply
			}
			if err := read(record.Record{list: []any{entry}}); err != nil {
				return nil, err
			}
			return c.seen(args[4].(bool)), nil
		},
		"unlock": func(args []any) (any, error) {
			c := empty(args[2])
			entry := unlocks(args[1].(string), "2020-03-01T09:00:00Z", args[0].(record.Record))
			if err := c.readSupply(record.Record{"supply": []any{entry}}); err != nil {
				return nil, err
			}
			return c.seen(false), nil
		},
	})
}

func TestParity_ReplayClock(t *testing.T) {
	parity(t, "clock.jsonl.gz", map[string]vector{
		"clock": func(args []any) (any, error) {
			running, err := NewClock(parsed(args[0]), parsed(args[1]), clock.System{})
			if err != nil {
				return nil, err
			}
			seen := []any{}
			for _, step := range args[2].([]any) {
				if err := running.Advance(parsed(step)); err != nil {
					seen = append(seen, err.Error())
					continue
				}
				seen = append(seen, timeprec.ISO(running.Now()))
			}
			return []any{seen, timeprec.ISO(running.Now())}, nil
		},
	})
}

func TestParity_reference_capture(t *testing.T) {
	parity(t, "captures.jsonl.gz", map[string]vector{"chosen": chosenCapture(t, fixture{phased: true})})
	parity(t, "single_phase.jsonl.gz", map[string]vector{"chosen_without_phases": chosenCapture(t, fixture{})})
}

func chosenCapture(t *testing.T, reference fixture) vector {
	return func(args []any) (any, error) {
		c := empty(nil)
		given := reference
		c.fixture = &given
		if args[3].(bool) {
			c.fixture.cutoffPolicy = exclusiveMinuteEnd
		}
		for _, value := range args[0].([]any) {
			row := record.CloneRecord(value.(record.Record))
			row["known_at"] = row["available_at"]
			if err := c.readWeb(record.Record{"web": []any{row}}); err != nil {
				return nil, err
			}
		}
		running, err := NewClock(parsed(args[2]), c.cutoff, clock.System{})
		if err != nil {
			return nil, err
		}
		w := &recorded{
			c: c, mode: FreshSession, clock: running, abort: &abort{stop: func() {}},
			reach: forward(running),
		}
		arguments := args[1].(record.Record)
		raw, err := record.Canonical(arguments)
		if err != nil {
			return nil, err
		}
		found, err := w.choose(t.Context(), contracts.ToolCall{Tool: pageTool, Raw: []byte(raw)}, arguments)
		if err != nil {
			return nil, err
		}
		if found.knownAt.After(running.Now()) {
			t.Error("the clock did not reach the chosen capture")
		}
		return found.result, nil
	}
}

func TestParity_evaluate_frozen(t *testing.T) {
	parity(t, "sealed.jsonl.gz", map[string]vector{"evaluated": func(args []any) (any, error) {
		output, intact := args[0], args[2].(bool)
		hashed := output
		if !intact {
			hashed = []any{output}
		}
		digest, err := record.SHA256(hashed)
		if err != nil {
			return nil, err
		}
		folder := t.TempDir()
		frozen, sealed := filepath.Join(folder, "outputs.json"), filepath.Join(folder, "sealed.json")
		write := func(path string, value record.Record) {
			text, err := record.Dumps(value, record.CanonicalStyle)
			must(t, err)
			must(t, os.WriteFile(path, text, 0o600))
		}
		write(frozen, record.Record{"status": args[1], "output": output, "output_sha256": digest})
		if intact && (args[1] == nil || args[1] == "COMPLETED") {
			write(sealed, record.Record{"assertions": args[3]})
		}
		return EvaluateFrozen(frozen, sealed)
	}})
}
