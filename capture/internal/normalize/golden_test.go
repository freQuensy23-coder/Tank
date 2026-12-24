package normalize_test

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type vector func(inst *venue.Instrument, args []any) (any, error)

func onVector(run vector) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		inst, args, err := parity.VectorArgs(c.Args)
		if err != nil {
			return nil, err
		}
		return run(inst, args)
	}
}

func payload(text any) (any, error) { return pyval.Decode([]byte(text.(string))) }

func optionalTime(value any) *time.Time {
	if value == nil {
		return nil
	}
	at := pytime.MustParse(value)
	return &at
}

func klineVector(inst *venue.Instrument, args []any) (any, error) {
	row, err := payload(args[0])
	if err != nil {
		return nil, err
	}
	fx, samples := normalize.NewFX(), map[time.Time]string{}
	for _, item := range pyval.List(args[2]) {
		sample := pyval.List(item)
		samples[pytime.MustParse(sample[0])] = sample[1].(string)
	}
	fx.Remember("USDT", samples)
	candle, err := normalize.KlineRecord(inst, row, pytime.MustParse(args[1]), fx)
	return parity.VectorResult(candle.Kline, err)
}

func oiVector(inst *venue.Instrument, args []any) (any, error) {
	raw, err := payload(args[0])
	if err != nil {
		return nil, err
	}
	options := pyval.Map(args[1])
	row, err := normalize.OIRecord(inst, pyval.Map(raw), normalize.OIOptions{
		Mark: options["mark"], MarkTS: options["mark_ts"], Received: optionalTime(options["received_ts"]), BucketS: options["bucket_size_s"],
	}, testkit.Now())
	return parity.VectorResult(row, err)
}

func fundingVector(inst *venue.Instrument, args []any) (any, error) {
	raw, err := payload(args[0])
	if err != nil {
		return nil, err
	}
	row, err := normalize.FundingRecord(inst, pyval.Map(raw), args[1].(string), normalize.FundingOptions{
		IntervalH: args[2], Received: optionalTime(args[3]),
	}, testkit.Now())
	return parity.VectorResult(row, err)
}

func liquidationVector(inst *venue.Instrument, args []any) (any, error) {
	raw, err := payload(args[0])
	if err != nil {
		return nil, err
	}
	row, err := normalize.LiquidationRecord(inst, pyval.Map(raw))
	return parity.VectorResult(row, err)
}

func TestParity_Records(t *testing.T) {
	golden.Run(t, "testdata/golden/records.jsonl.gz", map[string]func(golden.Case) (any, error){
		"kline":       onVector(klineVector),
		"oi":          onVector(oiVector),
		"funding":     onVector(fundingVector),
		"liquidation": onVector(liquidationVector),
	}, golden.CompareOptions{})
}
