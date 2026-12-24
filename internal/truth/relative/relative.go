package relative

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	lastTrade    = "LAST_TRADE"
	klineClose   = "KLINE_CLOSE"
	alignment    = "AS_OF_AT_EXACT_TARGET_BOUNDS"
	notEstimable = "NOT_ESTIMABLE"
	degenerate   = "DEGENERATE_HISTORY"
	payments     = "IDENTITY_PAYMENTS"
	minPeers     = 2
)

type Scope struct {
	Snapshot   model.Snapshot
	Registry   model.Registry
	Evidence   model.RelativeEvidence
	Start, End time.Time
	Outcome    bool
}

type calculation struct {
	Scope
	params     model.Params
	reference  *model.ReferencePrice
	entry      *model.Trade
	anchor     *model.Trade
	sample     *model.RelativeHorizon
	usable     bool
	resolution *int64
}

func Compute(p model.Params, scope Scope) (Relative, error) {
	c := calculation{Scope: scope, params: p}
	if len(c.Evidence.Horizons) > 0 {
		c.sample = &c.Evidence.Horizons[0]
		c.usable = p.HistoryUsable(c.sample.PriceFirstClose, c.sample.PriceLastClose)
		if c.sample.HistoryResolutionS != nil {
			c.resolution = model.Ptr(int64(*c.sample.HistoryResolutionS))
		}
	}
	var err error
	if c.reference, c.entry, err = c.priced(c.Evidence.Reference); err != nil {
		return Relative{}, err
	}
	if c.reference != nil {
		if c.anchor, err = model.ParseTrade(c.reference.AnchorTrade, c.reference.InstrumentID); err != nil {
			return Relative{}, err
		}
	}
	return c.document()
}

func (c calculation) priced(instrumentID string) (*model.ReferencePrice, *model.Trade, error) {
	reference, found := c.Evidence.ReferenceOf(instrumentID)
	if instrumentID == "" || !found {
		return nil, nil, nil
	}
	trade, err := model.ParseTrade(reference.EntryTrade, instrumentID)
	return &reference, trade, err
}

func (c calculation) document() (Relative, error) {
	out := Relative{
		ExpectedDirection: direction(c.Snapshot.Direction), Sign: repricingSign(c.Snapshot.Direction), EntrySource: klineClose,
		ReferenceVenue: optional(c.Evidence.Reference), ReferenceCoverage: c.referenceCoverage(), NormalRanges: c.normalRanges(),
		BetaBTC: 1, BetaETH: 1, BetaFlags: BetaFlags{model.Ptr("INSUFFICIENT_HISTORY"), model.Ptr("INSUFFICIENT_HISTORY")},
	}
	if out.ReferenceVenue == nil {
		out.ReferenceReason = model.Ptr(model.Incomplete)
	}
	if c.reference != nil {
		out.HourlyClose = c.reference.HourlyClose
	}
	if c.sample != nil {
		out.BetaBTC, out.BetaETH = c.sample.BetaBTC, c.sample.BetaETH
		out.BetaFlags = BetaFlags{c.betaFlag(c.sample.BetaBTCPairs, c.sample.BetaBTCOLS), c.betaFlag(c.sample.BetaETHPairs, c.sample.BetaETHOLS)}
	}
	var err error
	if out.EntryPrice, out.EntryObservedAt, err = entryPrice(c.reference, c.entry); err != nil {
		return Relative{}, err
	}
	if c.entry != nil {
		out.EntrySource = lastTrade
	}
	if out.BTCReference, err = c.outcomeBTC(); err != nil {
		return Relative{}, err
	}
	if out.Anchor, err = c.eventAnchor(); err != nil {
		return Relative{}, err
	}
	if out.Windows, err = c.windows(); err != nil {
		return Relative{}, err
	}
	event, _ := out.Windows.Get(model.Event)
	out.PreEventRunup = c.runup()
	out.RepricingBand = c.repricing(event.Return, out.Sign)
	out.MarketContext, out.ContextInputs = c.context()
	return out, nil
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func bounds(r *model.Range) *Bounds {
	if r == nil {
		return nil
	}
	return &Bounds{r.Low, r.High}
}

func direction(v any) any {
	number, ok := v.(json.Number)
	if !ok {
		return v
	}
	if whole, err := number.Int64(); err == nil {
		return whole
	}
	return string(number)
}

func repricingSign(direction any) int {
	for _, bearish := range [...]any{"BEARISH", "LOSER", -1} {
		if record.Equal(direction, bearish) {
			return -1
		}
	}
	return 1
}

func (c calculation) betaFlag(pairs int64, ols *float64) *string {
	switch {
	case pairs < int64(c.params.MinPairs()):
		return model.Ptr("INSUFFICIENT_HISTORY")
	case ols == nil:
		return model.Ptr(notEstimable)
	}
	return nil
}

func entryPrice(reference *model.ReferencePrice, trade *model.Trade) (*model.Dec, timeprec.Timestamp, error) {
	switch {
	case trade != nil:
		stamp, err := timeprec.Propagate(trade.Raw, "ts", timeprec.PropagateOptions{})
		return trade.Price, stamp, err
	case reference != nil:
		return reference.LastClose, reference.LastCloseStamp(), nil
	}
	return nil, timeprec.Timestamp{}, nil
}

func (c calculation) outcomeBTC() (Entry, error) {
	out := Entry{InstrumentID: optional(c.Registry.BTC)}
	reference, trade, err := c.priced(c.Registry.BTC)
	if err != nil {
		return out, err
	}
	if out.Price, out.ObservedAt, err = entryPrice(reference, trade); err != nil {
		return out, err
	}
	switch {
	case trade != nil:
		out.Source = model.Ptr(lastTrade)
	case out.Price != nil:
		out.Source = model.Ptr(klineClose)
	}
	if out.Price == nil {
		out.Reason = model.Ptr(model.Incomplete)
	}
	return out, nil
}

func (c calculation) referenceCoverage() model.Ordered[ReferenceCoverage] {
	var coverage model.Ordered[ReferenceCoverage]
	for _, r := range c.Evidence.References {
		if r.LastClose == nil || !slices.Contains(c.Registry.Candidates, r.InstrumentID) {
			continue
		}
		found := ReferenceCoverage{
			Complete: r.FlowVolumeNative != nil, ExpectedS: 86400, BoundarySegments: []any{}, Excluded: []ExcludedReference{},
			VolumeUnit: "NATIVE_TOKEN", VolumeNative: r.FlowVolumeNative,
		}
		if !found.Complete {
			venue := model.VenueOf(record.Record{"instrument_id": r.InstrumentID})
			found.Excluded = append(found.Excluded, ExcludedReference{venue, model.Incomplete, r.FlowDetail})
		}
		coverage = coverage.Set(r.InstrumentID, found)
	}
	return coverage
}

func (c calculation) eventAnchor() (Anchor, error) {
	out := Anchor{Type: model.Ptr(model.KnownAt), At: &c.Start, AnchorPrice: &AnchorPrice{Reason: model.Ptr(model.Incomplete)}}
	if c.Snapshot.Anchor != nil {
		out.Type = optional(c.Snapshot.Anchor.Type)
	}
	if c.anchor == nil {
		return out, nil
	}
	stamp, err := timeprec.Propagate(c.anchor.Raw, "ts", timeprec.PropagateOptions{})
	out.Price = c.anchor.Price
	out.AnchorPrice = &AnchorPrice{ObservedAt: stamp, Evidence: c.anchor.Raw, Source: model.Ptr(lastTrade)}
	return out, err
}

func (c calculation) history(name string, length time.Duration) (*model.RelativeHorizon, int64, *Diagnostic) {
	h, found := c.Evidence.Horizon(name)
	if !found {
		return nil, 0, nil
	}
	if !c.usable {
		return &h, 0, nil
	}
	out := &Diagnostic{
		TargetWindowS: model.Seconds(length), ResolutionS: c.resolution, Alignment: alignment, SampleCount: h.SampleCount,
	}
	if h.SampleCount != 0 {
		covered := model.Seconds((length + time.Minute - time.Microsecond).Truncate(time.Minute))
		lag := covered - model.Seconds(length)
		out.ObservedBounds, out.StalenessBounds = &Bounds{covered, covered}, &Bounds{lag, lag}
		out.Exact, out.LatestObservedAt = lag == 0, h.HistoryLastEnd
	}
	return &h, h.SampleCount, out
}

func lookbackStart(at time.Time, days float64) time.Time {
	whole, part := math.Modf(days)
	seconds, rest := math.Modf(part * 86400)
	span := time.Duration(whole)*model.Day + time.Duration(seconds)*time.Second
	return at.Add(-span - time.Duration(math.RoundToEven(rest*1e6))*time.Microsecond)
}

func (c calculation) normalRanges() model.Ordered[HorizonRange] {
	if !c.Outcome {
		return nil
	}
	var ranges model.Ordered[HorizonRange]
	for _, w := range []model.Window{
		{Name: model.W1H, Length: time.Hour}, {Name: model.W4H, Length: 4 * time.Hour}, {Name: model.W12H, Length: 12 * time.Hour},
		{Name: model.W24H, Length: model.Day}, {Name: model.W3D, Length: 3 * model.Day}, {Name: model.W7D, Length: 7 * model.Day},
	} {
		h, n, diagnostic := c.history(w.Name, w.Length)
		out := HorizonRange{
			Unit: "DECIMAL_RETURN", Window: w.Name, Start: lookbackStart(c.Start, c.params.LookbackDays), Cutoff: c.Start,
			Coverage: SampleCoverage{n}, Measurement: Measurement{Diagnostic: diagnostic},
		}
		if n != 0 {
			out.Value, out.ObservedAt = bounds(model.FloatRange(h.HistoryQ025, h.HistoryQ975)), diagnostic.LatestObservedAt
		} else {
			out.Reason = model.Ptr(notEstimable)
		}
		if c.resolution != nil && *c.resolution != 0 {
			out.Precision = model.Ptr("BUCKET(" + strconv.FormatInt(*c.resolution, 10) + "s)")
		}
		ranges = ranges.Set(w.Name, out)
	}
	return ranges
}

func durationOf(w model.Window) any {
	if w.Name == model.Event {
		return model.Seconds(w.Length)
	}
	return int64(w.Length / time.Second)
}

func (c calculation) windows() (model.Ordered[Window], error) {
	var windows model.Ordered[Window]
	peers := c.tradablePeers()
	for _, w := range model.AssessmentWindows(c.Start, c.End) {
		out := c.window(w)
		var err error
		if out.SectorAdjusted, out.SectorReason, err = c.sectorAdjusted(w.Name, out.RawReturn, peers); err != nil {
			return nil, err
		}
		windows = windows.Set(w.Name, out)
	}
	return windows, nil
}

func (c calculation) window(w model.Window) Window {
	h, n, diagnostic := c.history(w.Name, w.Length)
	seconds := durationOf(w)
	out := Window{
		Window: &w.Name, Start: model.Ptr(c.End.Add(-w.Length)), Cutoff: &c.End, Measure: model.Ptr("R_BTC_ADJ"),
		Coverage:    &VenueCoverage{optional(c.Evidence.Reference), c.Evidence.Reference != ""},
		ResolutionS: c.resolution, HistoryDurationS: seconds, RequestedS: seconds, Alignment: model.Ptr(alignment),
		Measurement: &Measurement{Diagnostic: diagnostic},
	}
	if diagnostic == nil {
		out.Measurement.Unmeasured = &Unmeasured{Reason: model.Incomplete, TargetWindowS: seconds}
	}
	if c.reference != nil && c.reference.LastCloseTime != nil {
		out.ObservedAt = c.reference.LastCloseStamp()
		out.Precision = &out.ObservedAt.Precision
	}
	if h != nil {
		out.RawReturn, out.BTCAdjusted, out.ETHAdjusted = h.RawReturn, h.BTCAdjustedReturn, h.ETHAdjustedReturn
	}
	out.Return = out.BTCAdjusted
	if c.Registry.Benchmark {
		out.BTCAdjusted, out.BTCReason = nil, model.Ptr("NOT_APPLICABLE_BENCHMARK")
		out.Return, out.Measure = out.RawReturn, model.Ptr("R_RAW")
	}
	if n == 0 {
		out.NormalReason = model.Ptr(model.Incomplete)
		return out
	}
	if out.Return != nil {
		out.Percentile = h.Percentile
	}
	normal := model.FloatRange(h.HistoryQ025, h.HistoryQ975)
	if normal == nil {
		out.NormalReason = model.Ptr(degenerate)
	}
	out.NormalRange, out.BeyondNormal = bounds(normal), model.Beyond(out.Return, normal)
	return out
}

func (c calculation) tradablePeers() []string {
	listed := func(peers []model.Peer) []string {
		var ids []string
		for _, peer := range peers {
			if slices.ContainsFunc(c.Evidence.Peers, func(r model.SectorReturn) bool { return r.InstrumentID == peer.InstrumentID }) {
				ids = append(ids, peer.InstrumentID)
			}
		}
		return ids
	}
	if ids := listed(c.Registry.SectorPeers); len(ids) >= minPeers {
		return ids
	}
	return listed(c.Registry.DefiPeers)
}

func (c calculation) sectorAdjusted(window string, raw *float64, peers []string) (*float64, *string, error) {
	if c.Registry.Sector == payments {
		return nil, model.Ptr("NOT_APPLICABLE"), nil
	}
	var returns []float64
	for _, id := range peers {
		for _, r := range c.Evidence.Peers {
			if r.InstrumentID == id && r.Name == window && r.PeerReturn != nil {
				returns = append(returns, *r.PeerReturn)
			}
		}
	}
	if c.Registry.Sector == "" || raw == nil || len(returns) < minPeers {
		return nil, model.Ptr(notEstimable), nil
	}
	mean, err := num.FloatMean(returns)
	if err != nil {
		return nil, nil, err
	}
	return model.Ptr(*raw - mean), nil, nil
}
