package review

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func instant(value any) time.Time {
	at, err := timeprec.ParseTime(value)
	if err != nil {
		panic(err)
	}
	return at
}

func maybeInstant(value any) *time.Time {
	if value == nil {
		return nil
	}
	return ref(instant(value))
}

func jsonText(value any) *string {
	if value == nil {
		return nil
	}
	data, err := record.Dumps(value, record.Style{SortKeys: true})
	if err != nil {
		panic(err)
	}
	return ref(string(data))
}

type storedBars []any

func (s storedBars) Bars(_ context.Context, instrument string, from, to, now time.Time) ([]marketdata.FlowBar, error) {
	var bars []marketdata.FlowBar
	for _, value := range s {
		row := value.(record.Record)
		at := instant(row["minute_start"])
		if row["instrument_id"] != instrument || at.Before(from) || !at.Before(to) || instant(row["recorded_at"]).After(now) {
			continue
		}
		buys, _ := record.Int(row, "n_buy")
		sells, _ := record.Int(row, "n_sell")
		bars = append(bars, marketdata.FlowBar{
			MinuteStart: at, NBuy: uint32(buys), NSell: uint32(sells), H: decimal(row["h"]), L: decimal(row["l"]),
			LastTrade: jsonText(row["last_trade"]), Complete: row["complete"] == true,
			BoundarySegments: jsonText(row["boundary_segments"]), ReferencePoints: jsonText(row["reference_points"]),
		})
	}
	return bars, nil
}

func decimal(value any) *pydec.Dec {
	if value == nil {
		return nil
	}
	found, err := num.FromAny(value)
	if err != nil {
		panic(err)
	}
	return &found
}

func TestParity_outcome(t *testing.T) {
	golden.Run(t, "testdata/golden/outcome.jsonl.gz", map[string]func(golden.Case) (any, error){
		"price_return": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			endpoint, err := num.FromAny(args[0])
			if err != nil {
				return nil, err
			}
			return priceReturn(endpoint, args[1])
		},
		"outcome": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			decided := args[0].(record.Record)
			var fired []Fired
			for _, value := range args[2].([]any) {
				row := value.(record.Record)
				fired = append(fired, Fired{
					WatchID: record.Str(row, "watch_id"), TokenID: record.StrPtr(row, "token_id"), FiredAt: instant(row["fired_at"]),
				})
			}
			truth, _ := args[1].(record.Record)
			outcome, err := Outcome(t.Context(), Decision{
				AnalysisID: record.Str(decided, "analysis_id"), TokenID: record.Str(decided, "token_id"),
				Start: instant(decided["start"]), Outlook: record.Map(decided, "outlook"), Truth: truth,
			}, fired, storedBars(args[3].([]any)), instant(args[4]))
			if err != nil {
				return nil, err
			}
			return outcome, nil
		},
	}, golden.CompareOptions{})
}

func TestParity_metrics(t *testing.T) {
	golden.Run(t, "testdata/golden/metrics.jsonl.gz", map[string]func(golden.Case) (any, error){
		"accepted_checks": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			checks, err := checksOf(args[0])
			if err != nil {
				return nil, err
			}
			return len(checks.cards) + len(checks.events), nil
		},
		"metrics": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			checks, err := checksOf(args[1])
			if err != nil {
				return nil, err
			}
			return metricsOf(ledgerOf(args[0].(record.Record)), checks, instant(args[2]), instant(args[3]), instant(args[4]))
		},
	}, golden.CompareOptions{})
}

func ledgerOf(document record.Record) ledger {
	found := ledger{truths: map[string]ledgerTruth{}}
	for id, value := range record.Map(document, "truths") {
		row := value.(record.Record)
		found.truths[id] = ledgerTruth{
			AnalysisID: id, MoveClass: record.StrPtr(row, "move_class"), DecisiveFacts: json.RawMessage(*jsonText(orNull(row["decisive_facts"]))),
		}
	}
	for _, value := range record.List(document, "cards") {
		row := value.(record.Record)
		version, _ := record.Int(row, "version")
		card := ledgerCard{
			EventID: record.Str(row, "event_id"), Version: int32(version), Class: record.Str(row, "class"),
			Evidence: json.RawMessage(*jsonText(row["evidence"])),
		}
		if delivery := record.Map(row, "delivery"); delivery != nil {
			card.Delivered, card.SentAt = true, maybeInstant(delivery["sent_at"])
		}
		for _, value := range record.List(row, "reviews") {
			label := value.(record.Record)
			card.Reviews = append(card.Reviews, rows.Review{Label: record.Str(label, "label"), At: record.Str(label, "at")})
		}
		found.cards = append(found.cards, card)
	}
	for _, value := range record.List(document, "events") {
		row := value.(record.Record)
		found.events = append(found.events, ledgerEvent{
			EventID: record.Str(row, "event_id"), Class: record.StrPtr(row, "class"), KnownAt: instant(row["known_at"]),
			PublicAt: maybeInstant(row["public_at"]), PublicPrecision: record.StrPtr(row, "public_precision"),
			Sources: record.Strings(row, "sources"),
		})
	}
	return found
}

func orNull(value any) any {
	if value == nil {
		return []any{}
	}
	return value
}
