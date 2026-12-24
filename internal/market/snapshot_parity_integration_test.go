//go:build integration

package market

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type scenario struct {
	Documents record.Record            `json:"documents"`
	Orders    []order                  `json:"orders"`
	Streams   []captureapi.StreamState `json:"streams"`
	Klines    []struct {
		InstrumentID string    `json:"instrument_id"`
		TokenID      string    `json:"token_id"`
		Venue        string    `json:"venue"`
		OpenTime     time.Time `json:"open_time"`
		Close        string    `json:"c"`
		Complete     bool      `json:"complete"`
		RecordedAt   time.Time `json:"recorded_at"`
	} `json:"klines"`
	Supply []record.Record `json:"supply"`
	Runs   []struct {
		EventID    string              `json:"event_id"`
		TokenID    string              `json:"token_id"`
		Anchor     time.Time           `json:"anchor"`
		Status     rows.BackfillStatus `json:"status"`
		Reason     *string             `json:"reason"`
		FinishedAt *time.Time          `json:"finished_at"`
	} `json:"runs"`
	Asked []step `json:"asked"`
}

type step struct {
	Do      string          `json:"do"`
	EventID string          `json:"event_id"`
	TokenID string          `json:"token_id"`
	Cutoff  time.Time       `json:"cutoff"`
	Anchor  json.RawMessage `json:"anchor"`
	Metrics []string        `json:"metrics"`
}

func TestParity_snapshot(t *testing.T) {
	golden.Run(t, "testdata/golden/snapshots.jsonl.gz", map[string]func(golden.Case) (any, error){
		"snapshots": func(c golden.Case) (any, error) { return snapshots(t, c.Args) },
	}, golden.CompareOptions{IntEqFloat: true, Ignore: []string{"tier_basis", "hot_events", "backfill_id", "started_at"}})
}

func snapshots(t *testing.T, raw []byte) (any, error) {
	var args scenario
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	h := newHarness(t, testkit.Postgres(t), testkit.ClickHouse(t), generationOf(t, settings(false), args.Documents))
	h.server.streams = args.Streams
	h.fill(t, args)
	results := []any{}
	for _, asked := range args.Asked {
		result, err := h.answer(t, asked)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(record.List(result, "supply"), bySupply)
		results = append(results, result)
	}
	return results, nil
}

func bySupply(a, b any) int {
	left, right := a.(record.Record), b.(record.Record)
	for _, name := range []string{"kind", "chain", "ts"} {
		if order := cmp.Compare(record.Str(left, name), record.Str(right, name)); order != 0 {
			return order
		}
	}
	return 0
}

func (h *harness) fill(t *testing.T, args scenario) {
	t.Helper()
	known := map[string]bool{}
	for _, o := range args.Orders {
		if !known[o.EventID] {
			addEvents(t, h.store, event{ID: o.EventID, KnownAt: testkit.Now()})
			known[o.EventID] = true
		}
		addOrder(t, h.store, o, o.ActiveFrom)
	}
	for _, run := range args.Runs {
		reason := run.Reason
		if !finished(run.Status) {
			reason = nil
		}
		setBackfill(t, h.store, run.EventID, run.TokenID, run.Status, reason, run.FinishedAt)
	}
	for _, k := range args.Klines {
		price := dec(t, k.Close)
		insert(t, h.series, k.RecordedAt, marketdata.Kline{
			Instrument: marketdata.Instrument{InstrumentID: k.InstrumentID, TokenID: k.TokenID, Venue: k.Venue},
			OpenTime:   k.OpenTime, O: price, H: price, L: price, C: price, VolumeNative: dec(t, "1"), Complete: k.Complete,
		})
	}
	inTx(t, h.store, func(ctx context.Context, tx store.Tx) error {
		for _, row := range args.Supply {
			obs, err := readingOf(row)
			if err != nil {
				return err
			}
			if err := capturedb.AddSupply(ctx, tx, obs); err != nil {
				return err
			}
		}
		return nil
	})
}

func readingOf(row record.Record) (rows.SupplyObs, error) {
	at, err := time.Parse(time.RFC3339, record.Str(row, "ts"))
	obs := rows.SupplyObs{
		TokenID: record.Str(row, "token_id"), Kind: rows.SupplyKind(record.Str(row, "kind")), Chain: record.Str(row, "chain"), TS: at,
	}
	if reason, given := row["reason"].(string); given {
		obs.Reason = &reason
	}
	obs.Payload = record.CloneRecord(row)
	for _, column := range []string{"token_id", "kind", "chain", "ts", "available", "reason"} {
		delete(obs.Payload, column)
	}
	return obs, err
}

func (h *harness) answer(t *testing.T, asked step) (record.Record, error) {
	t.Helper()
	ctx := testkit.Context(t)
	if asked.Do == "wait" {
		var anchor time.Time
		if err := json.Unmarshal(asked.Anchor, &anchor); err != nil {
			return nil, err
		}
		return h.Wait(ctx, asked.EventID, asked.TokenID, anchor, 0)
	}
	var given *struct {
		Type      string    `json:"type"`
		TS        time.Time `json:"ts"`
		Precision *string   `json:"ts_prec"`
	}
	if err := json.Unmarshal(asked.Anchor, &given); err != nil {
		return nil, err
	}
	var anchor *contracts.Anchor
	if given != nil {
		anchor = &contracts.Anchor{At: given.TS, Kind: given.Type, Exact: given.Precision != nil && *given.Precision == "EXACT"}
	}
	m := contracts.Moment{Cutoff: asked.Cutoff}
	if asked.Do == "condition" {
		var needed []condexpr.Requirement
		for _, metric := range asked.Metrics {
			needed = append(needed, condexpr.Requirement{Metric: metric})
		}
		return h.ConditionSnapshot(ctx, "E0", asked.TokenID, m, anchor, needed)
	}
	return h.Snapshot(ctx, "E0", asked.TokenID, m, anchor)
}
