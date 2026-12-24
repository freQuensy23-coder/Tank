package flow

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const usdUnit = "USD"

func (in Input) DerivativesTruth(window string, start, end time.Time) (model.Derivatives, error) {
	perps := in.perps()
	d := model.Derivatives{
		PerVenue: make([]model.VenueDerivatives, len(perps)), Synchronized: in.SynchronizedOI(window, end.Sub(start), perps),
		LeadLag: model.LeadLag{FirstMover: model.MoverUnknown, Sequence: []model.FirstExit{}},
	}
	for n, i := range perps {
		capture, err := in.liquidationCapture(i.InstrumentID, start, end)
		if err != nil {
			return model.Derivatives{}, err
		}
		change, endpoint := in.windowOI(window, i.InstrumentID, end.Sub(start))
		v := model.VenueDerivatives{
			Venue: i.Venue, InstrumentID: i.InstrumentID, Coverage: model.VenueRef{Venue: i.Venue},
			OIChange: change, LiqCapture: capture, BasisBps: endpoint.BasisBps,
		}
		if change == nil {
			v.OIUnavailable = &model.OIUnavailable{Reason: model.Incomplete}
		}
		funding, _ := in.Evidence.Funding.Venue(window, i.InstrumentID)
		setFunding(&v, funding, in.Params)
		liquidations, _ := in.Evidence.Funding.LiquidationsOf(window, i.InstrumentID)
		setLiquidations(&v, liquidations, i)
		d.PerVenue[n] = v
	}
	d.FundingDispersion8h = dispersion(fundingRates(d.PerVenue))
	d.Liquidations = liquidationTotals(d.PerVenue)
	d.IncrementalShare, d.IncrementalCoverage = in.incrementalVolume(window)
	return d, nil
}

func (in Input) perps() []model.Instrument {
	var perps []model.Instrument
	for _, i := range in.Snapshot.Perps() {
		if !slices.ContainsFunc(perps, func(known model.Instrument) bool { return known.InstrumentID == i.InstrumentID }) {
			perps = append(perps, i)
		}
	}
	return perps
}

func (in Input) incrementalVolume(window string) (*model.IncrementalShare, model.MarketCoverage) {
	spot, spotCoverage := in.volumeIncrement(window, true)
	perp, perpCoverage := in.volumeIncrement(window, false)
	coverage := model.MarketCoverage{Spot: spotCoverage, Perp: perpCoverage}
	if spot == nil || perp == nil || *spot+*perp == 0 {
		return nil, coverage
	}
	total := *spot + *perp
	return &model.IncrementalShare{
		Spot: model.RatioFloat(spot, &total), Perp: model.RatioFloat(perp, &total),
		IncrementUSD: model.MarketIncrement{Spot: *spot, Perp: *perp},
	}, coverage
}

func (in Input) volumeIncrement(window string, spot bool) (*float64, model.VolumeCoverage) {
	coverage := model.VolumeCoverage{Instruments: []string{}, Unit: usdUnit}
	for _, id := range in.Evidence.Volume.Instruments {
		if strings.Contains(id, ":spot:") == spot {
			coverage.Instruments = append(coverage.Instruments, id)
		}
	}
	slices.Sort(coverage.Instruments)
	coverage.Complete = len(coverage.Instruments) > 0
	var current, previous []float64
	for _, id := range coverage.Instruments {
		volume, _ := in.Evidence.Volume.Window(window, id)
		if volume.CurrentUSD == nil || volume.PreviousUSD == nil {
			coverage.Complete = false
			break
		}
		current, previous = append(current, *volume.CurrentUSD), append(previous, *volume.PreviousUSD)
	}
	if !coverage.Complete {
		coverage.Reason = model.Ptr(model.Incomplete)
		return nil, coverage
	}
	return model.Ptr(max(0, model.SumFloats(current)-model.SumFloats(previous))), coverage
}

func (in Input) liquidationCapture(instrumentID string, start, end time.Time) (model.LiquidationCapture, error) {
	since, through := in.watermark("coverage_start", instrumentID), in.watermark("observed_through", instrumentID)
	capture := model.LiquidationCapture{Start: shown(since), ObservedThrough: shown(through)}
	if record.Truthy(since) && record.Truthy(through) {
		from, err := timeprec.ParseTime(since)
		if err != nil {
			return model.LiquidationCapture{}, err
		}
		if !from.After(start) {
			until, err := timeprec.ParseTime(through)
			if err != nil {
				return model.LiquidationCapture{}, err
			}
			capture.Complete = !until.Before(end)
		}
	}
	if !capture.Complete {
		capture.Reason = model.Ptr(model.Incomplete)
	}
	return capture, nil
}

func (in Input) watermark(field, instrumentID string) any {
	value := record.Path(in.Snapshot.CaptureMetadata, "collections", "liquidations", field, instrumentID)
	if moment, ok := value.(time.Time); ok {
		return timeprec.ISO(moment)
	}
	return value
}

func shown(value any) *string {
	if value == nil {
		return nil
	}
	return model.Ptr(record.PyStr(value))
}

func setLiquidations(v *model.VenueDerivatives, r model.LiquidationWindow, i model.Instrument) {
	v.LiqSourceCoverage = i.LiqCoverage
	if v.LiqSourceCoverage == "" {
		v.LiqSourceCoverage = usualCoverage(i.Venue)
	}
	v.LiqCoverage = v.LiqSourceCoverage
	if v.LiqCoverage == model.LiquidationsComplete && !v.LiqCapture.Complete {
		v.LiqCoverage = model.LiquidationsUnknown
	}
	counted := v.LiqCoverage == model.LiquidationsComplete || v.LiqCoverage == model.LiquidationsSampled
	observed := r.Observations > 0 || v.LiqCapture.Complete && counted
	amount := func(count, missing int64, sum *float64) *model.Dec {
		switch {
		case count == 0 && observed:
			return model.Ptr(model.Zero())
		case count == 0 || missing != 0:
			return nil
		}
		return model.DecOf(sum)
	}
	v.LiqLongCount, v.LiqShortCount = r.LongCount, r.ShortCount
	v.LiqLongUSD, v.LiqLongNative = amount(r.LongCount, r.LongUSDMissing, r.LongUSD), amount(r.LongCount, r.LongNativeMissing, r.LongNative)
	v.LiqShortUSD, v.LiqShortNative = amount(r.ShortCount, r.ShortUSDMissing, r.ShortUSD), amount(r.ShortCount, r.ShortNativeMissing, r.ShortNative)
	v.LiqLongUSDReason, v.LiqShortUSDReason = unless(v.LiqLongUSD), unless(v.LiqShortUSD)
}

func usualCoverage(venue string) string {
	switch venue {
	case "bybit":
		return model.LiquidationsComplete
	case "binance", "okx":
		return model.LiquidationsSampled
	}
	return model.LiquidationsNotSupported
}

func unless(amount *model.Dec) *string {
	if amount == nil {
		return model.Ptr(model.Incomplete)
	}
	return nil
}

func liquidationTotals(venues []model.VenueDerivatives) model.LiquidationTotals {
	totals := func(coverage string) (model.SideTotals, model.SideReasons) {
		var long, short []*model.Dec
		for _, v := range venues {
			if v.LiqCoverage == coverage {
				long, short = append(long, v.LiqLongUSD), append(short, v.LiqShortUSD)
			}
		}
		sides := model.SideTotals{Long: sum(long), Short: sum(short)}
		return sides, model.SideReasons{Long: unless(sides.Long), Short: unless(sides.Short)}
	}
	var t model.LiquidationTotals
	t.Complete, t.CompleteReasons = totals(model.LiquidationsComplete)
	t.Sampled, t.SampledReasons = totals(model.LiquidationsSampled)
	return t
}

func sum(amounts []*model.Dec) *model.Dec {
	if len(amounts) == 0 || slices.Contains(amounts, nil) {
		return nil
	}
	total := model.Zero()
	for _, amount := range amounts {
		total = num.Add(total, *amount)
	}
	return &total
}

func dispersion(rates []model.Dec) *model.Dec {
	if len(rates) < 2 {
		return nil
	}
	return model.Ptr(num.Sub(slices.MaxFunc(rates, pydec.Cmp), slices.MinFunc(rates, pydec.Cmp)))
}
