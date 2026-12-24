package flow

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const noSynchronizedPrice = "SYNCHRONIZED_MARK_OR_QUOTE_RATE_UNAVAILABLE"

func OIStats(p model.Params, e model.OIEndpoint, h model.OIHistory, length time.Duration) *model.OIChange {
	if e.StartObservedAt == nil || e.EndObservedAt == nil || e.NativeStart == nil || e.NativeEnd == nil || *e.NativeStart <= 0 || *e.NativeEnd < 0 {
		return nil
	}
	native, usd := OINormalRanges(p, h, length)
	moved := *e.NativeEnd / *e.NativeStart - 1
	c := &model.OIChange{
		RequestedWindowS: model.Seconds(length), ObservedWindowS: model.Seconds(e.EndObservedAt.Sub(*e.StartObservedAt)),
		NativeVersusNormal: position(&moved, native), NativeStart: e.NativeStart, NativeEnd: e.NativeEnd, NativeChange: &moved,
		USDStart: e.USDStart, USDEnd: e.USDEnd, Decomposition: decomposition(e),
		NativeNormalRange: list(native), USDNormalRange: list(usd), NativeBeyond: model.Beyond(&moved, native),
		StartObservedAt: e.StartStamp(), EndObservedAt: e.EndStamp(),
	}
	if c.EndObservedAt.Precision != "" {
		c.Precision = &c.EndObservedAt.Precision
	}
	if e.USDStart != nil && e.USDEnd != nil && *e.USDStart > 0 {
		c.USDChange = model.Ptr(*e.USDEnd / *e.USDStart - 1)
	} else {
		c.USDReason, c.USDDetail = model.Ptr(model.Incomplete), model.Ptr(noSynchronizedPrice)
	}
	c.USDBeyond = model.Beyond(c.USDChange, usd)
	c.Class = oiClass(c.NativeBeyond, c.USDBeyond, c.Decomposition)
	c.ClassificationReady = c.Class != nil
	return c
}

func position(v *float64, r *model.Range) *string {
	switch {
	case v == nil || r == nil:
		return nil
	case *v > r.High:
		return model.Ptr(model.Above)
	case *v < r.Low:
		return model.Ptr(model.Below)
	}
	return model.Ptr(model.Inside)
}

func list(r *model.Range) []float64 {
	if r == nil {
		return nil
	}
	return r.List()
}

func decomposition(e model.OIEndpoint) model.OIDecomposition {
	var before *float64
	if e.USDStart != nil {
		before = model.Ptr(*e.USDStart / *e.NativeStart)
	}
	after := e.EndMark
	if e.USDEnd != nil && *e.NativeEnd != 0 {
		after = model.Ptr(*e.USDEnd / *e.NativeEnd)
	}
	if before == nil || after == nil {
		return model.OIDecomposition{Reason: model.Incomplete, Detail: noSynchronizedPrice}
	}
	d := model.Decompose(model.FromFloat(*e.NativeStart), model.FromFloat(*e.NativeEnd), model.FromFloat(*before), model.FromFloat(*after))
	if d.PositionShare != nil {
		*d.PositionShare = math.Abs(*d.PositionShare)
	}
	return model.OIDecomposition{Position: &d.Position, Markup: &d.Markup, Interaction: &d.Interaction, PositionShare: d.PositionShare}
}

func oiClass(nativeBeyond, usdBeyond *bool, d model.OIDecomposition) *string {
	switch {
	case nativeBeyond == nil:
		return nil
	case *nativeBeyond:
		if d.PositionShare == nil {
			return nil
		}
		moved := model.Abs(*d.Position)
		if twice(moved).Cmp(num.Add(num.Add(moved, model.Abs(*d.Markup)), model.Abs(*d.Interaction))) > 0 {
			return model.Ptr(model.OIRealNative)
		}
	case usdBeyond == nil:
		return nil
	case *usdBeyond:
		return model.Ptr(model.OIPriceMarkup)
	}
	return model.Ptr(model.OIMixed)
}

func OINormalRanges(p model.Params, h model.OIHistory, length time.Duration) (native, usd *model.Range) {
	if !p.HistoryUsable(h.FirstObservation, h.LastObservation) {
		return nil, nil
	}
	spanning := func(low, high *float64, first, last *time.Time) *model.Range {
		if low == nil || high == nil || first == nil || last == nil || model.Seconds(last.Sub(*first)+length) < p.HistoryMinDays*secondsPerDay {
			return nil
		}
		return &model.Range{Low: *low, High: *high}
	}
	return spanning(h.NativeLow, h.NativeHigh, h.NativeFirstEnd, h.NativeLastEnd), spanning(h.USDLow, h.USDHigh, h.USDFirstEnd, h.USDLastEnd)
}

func (in Input) windowOI(window, instrumentID string, length time.Duration) (*model.OIChange, model.OIEndpoint) {
	endpoint, _ := in.Evidence.OI.Endpoint(window, instrumentID)
	history, _ := in.Evidence.OI.HistoryOf(window, instrumentID)
	return OIStats(in.Params, endpoint, history, length), endpoint
}

func (in Input) SynchronizedOI(window string, length time.Duration, perps []model.Instrument) *model.OIChange {
	change, endpoint := in.windowOI(window, model.Composite, length)
	if change == nil {
		return nil
	}
	members := strings.Split(endpoint.Cohort, ",")
	change.Venues = []string{}
	for _, i := range perps {
		if slices.Contains(members, i.InstrumentID) {
			change.Venues = append(change.Venues, i.Venue)
		}
	}
	return change
}
