package condition

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
	"github.com/freQuensy23-coder/Tank/internal/truth/relative"
)

const notSupported = "NOT_SUPPORTED"

type measured struct {
	document     record.Record
	stale        bool
	observations []any
	available    map[string]bool
	coverage     any
}

type measuredKey struct {
	domain domain
	window string
}

type evaluation struct {
	flow.Input
	end       time.Time
	requested []condexpr.Requirement
	result    record.Record
}

func Values(in flow.Input, requirements []condexpr.Requirement) (record.Record, error) {
	e := evaluation{Input: in, end: in.Snapshot.Cutoff, result: record.Record{
		"spot": record.Record{}, "derivatives": record.Record{"windows": record.Record{}}, "relative": record.Record{},
	}}
	for _, r := range requirements {
		r.Window = windowName(r)
		e.requested = append(e.requested, r)
	}
	slices.SortFunc(e.requested, func(a, b condexpr.Requirement) int {
		return cmp.Or(cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Window, b.Window))
	})
	e.requested = slices.Compact(e.requested)
	unavailable, proofs, known := []any{}, []any{}, map[measuredKey]measured{}
	refuse := func(r condexpr.Requirement, reason string) {
		unavailable = append(unavailable, record.Record{"metric": r.Metric, "window": r.Window, "reason": reason})
	}
	for _, r := range e.requested {
		key := measuredKey{domainOf(r.Metric), r.Window}
		window := model.Window{Name: r.Window, Length: lengthOf(in.Snapshot, r.Window)}
		if key.domain == noDomain || window.Length <= 0 {
			refuse(r, notSupported)
			continue
		}
		if key.domain == confidenceDomain || key.domain == stateDomain {
			key.window = ""
		}
		value, reused := known[key]
		if !reused {
			var err error
			if value, err = e.measure(key.domain, window); err != nil {
				return nil, err
			}
			known[key] = value
			e.store(key.domain, window.Name, value.document)
		}
		available := value.available[""] || value.available[r.Metric]
		proof := record.Record{
			"metric": r.Metric, "window": r.Window, "reused": reused, "reason": nil, "observations": value.observations,
			"available": available, "coverage": value.coverage,
		}
		if !available {
			refuse(r, model.Incomplete)
		}
		if !available || value.stale {
			proof["reason"] = model.Incomplete
		}
		proofs = append(proofs, proof)
	}
	e.result["_condition_evaluation"] = record.Record{
		"requires_market_truth": []any{}, "unavailable_metrics": unavailable, "proofs": proofs, "transient": true,
	}
	cutoff, err := timeprec.Propagate(in.Snapshot.Raw, "cutoff", timeprec.PropagateOptions{})
	if err != nil {
		return nil, err
	}
	e.result["cutoff"] = timeprec.ISO(e.end)
	cutoff.Into(e.result, "cutoff")
	plain, err := record.Jsonable(e.result)
	if err != nil {
		return nil, err
	}
	return plain.(record.Record), nil
}

func (e evaluation) measure(d domain, window model.Window) (measured, error) {
	switch d {
	case spotDomain:
		return e.spot(window)
	case interestDomain:
		return e.interest(window)
	case fundingDomain:
		return e.funding(window)
	case closeDomain:
		return e.hourlyClose()
	case confidenceDomain:
		return e.confidence()
	case depthDomain:
		return e.depth()
	case stateDomain:
		return e.state()
	}
	return e.relative()
}

func (e evaluation) store(d domain, window string, value record.Record) {
	windows := record.Map(record.Map(e.result, "derivatives"), "windows")
	switch d {
	case spotDomain:
		record.Map(e.result, "spot")[window] = value
	case interestDomain, fundingDomain:
		if windows[window] == nil {
			windows[window] = record.Record{"per_venue": []any{}, "synchronized": nil}
		}
		maps.Copy(record.Map(windows, window), value)
	case closeDomain, relativeDomain:
		maps.Copy(record.Map(e.result, "relative"), value)
	case confidenceDomain:
		e.result["data_confidence"] = value
	case depthDomain:
		e.result["liquidity"] = value
	case stateDomain:
		for name, pack := range record.Map(record.Map(value, "derivatives"), "windows") {
			maps.Copy(pack.(record.Record), e.requestedDerivatives(name, record.Map(windows, name)))
			windows[name] = pack
		}
		maps.Copy(e.result, value)
		e.result["derivatives"] = record.Record{"windows": windows}
	}
}

func (e evaluation) requestedDerivatives(window string, known record.Record) record.Record {
	kept := record.Record{}
	for _, r := range e.requested {
		if r.Window != window {
			continue
		}
		switch domainOf(r.Metric) {
		case interestDomain:
			kept["synchronized"] = known["synchronized"]
		case fundingDomain:
			kept["per_venue"] = known["per_venue"]
		}
	}
	return kept
}

func (e evaluation) spotOf(window model.Window) (model.Spot, error) {
	start := e.end.Add(-window.Length)
	spot, err := flow.SpotTruth(e.Params, model.FlowRows(e.Evidence.Flow.Spot, window.Name, false),
		flow.TickerVolumes(e.Evidence.Series.Tickers), start, e.end)
	spot.Window, spot.Start, spot.Cutoff = window.Name, start, e.end
	return spot, err
}

func (e evaluation) spot(window model.Window) (out measured, err error) {
	spot, err := e.spotOf(window)
	if err != nil {
		return out, err
	}
	out.document, err = documentOf(spot)
	without(out.document, "window", "start", "cutoff", "observed_at", "precision")
	out.available, out.coverage = map[string]bool{"": spot.Direction != nil}, out.document["coverage"]
	return out, err
}

func (e evaluation) observe(series, instrumentID string) (observation record.Record, fresh bool) {
	latest, found := model.SeriesHealth{}, false
	for _, r := range e.Evidence.Series.HealthOf(series, instrumentID) {
		if r.LastAt == nil {
			continue
		}
		if !found || cmp.Or(r.LastAt.Compare(*latest.LastAt), cmp.Compare(r.MetricKey, latest.MetricKey), cmp.Compare(r.Kind, latest.Kind)) > 0 {
			latest, found = r, true
		}
	}
	stamp := timeprec.Missing("")
	key := quality.Series{}
	if found {
		stamp, key = latest.LastStamp(), quality.Series{InstrumentID: instrumentID, MetricKey: latest.MetricKey, Kind: latest.Kind}
	}
	cadence := quality.CaptureCadence(e.Snapshot, series, key)
	observation = stamp.Fields("observed_at")
	observation["instrument_id"], observation["cadence_s"], observation["cadence_source"] = instrumentID, optional(cadence.Seconds), cadence.Source
	return observation, found && cadence.Seconds != nil && model.Seconds(e.end.Sub(*latest.LastAt)) <= *cadence.Seconds
}

func optional(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func (e evaluation) interest(window model.Window) (out measured, err error) {
	derivatives, err := e.DerivativesTruth(window.Name, e.end.Add(-window.Length), e.end)
	if err != nil {
		return out, err
	}
	joint := derivatives.Synchronized
	out.observations = []any{}
	if joint != nil {
		for _, v := range derivatives.PerVenue {
			if !slices.Contains(joint.Venues, v.Venue) {
				continue
			}
			seen, fresh := e.observe(model.SeriesOI, v.InstrumentID)
			out.observations, out.stale = append(out.observations, seen), out.stale || !fresh
		}
	}
	out.document, out.coverage = record.Record{"synchronized": nil}, record.Record{"venues": []any{}}
	if joint == nil || out.stale {
		return out, nil
	}
	shown, err := documentOf(joint)
	if err != nil {
		return out, err
	}
	out.document["synchronized"], out.coverage = shown, record.Record{"venues": shown["venues"]}
	out.available = map[string]bool{
		"deriv.native_oi_chg_pct": joint.NativeChange != nil, "deriv.native_oi_vs_normal": joint.NativeVersusNormal != nil,
		"deriv.oi_class": joint.Class != nil,
	}
	return out, nil
}

func (e evaluation) funding(window model.Window) (out measured, err error) {
	derivatives, err := e.DerivativesTruth(window.Name, e.end.Add(-window.Length), e.end)
	if err != nil {
		return out, err
	}
	venues := derivatives.PerVenue
	known := len(venues) > 0
	out.observations = []any{}
	for i := range venues {
		seen, fresh := e.observe(model.SeriesFunding, venues[i].InstrumentID)
		out.observations = append(out.observations, seen)
		if !fresh {
			out.stale, venues[i].FundingVersusNormal = true, nil
		}
		known = known && venues[i].FundingVersusNormal != nil
	}
	shown, err := model.Document(venues)
	out.document, out.available = record.Record{"per_venue": Records(shown)}, map[string]bool{"": known}
	return out, err
}

func (e evaluation) hourlyClose() (measured, error) {
	reference, _ := e.Evidence.Relative.ReferenceOf(e.Evidence.Relative.Reference)
	if e.Evidence.Relative.Reference == "" || reference.HourlyCloseTime == nil || !reference.HourlyCloseTime.Equal(e.end.UTC().Truncate(time.Hour)) {
		reference = model.ReferencePrice{}
	}
	out := measured{
		document:     reference.HourlyCloseStamp().Fields("close_1h_observed_at"),
		observations: []any{}, available: map[string]bool{"": reference.HourlyClose != nil},
	}
	out.document["ref_venue"], out.document["close_1h_price"] = nil, nil
	if e.Evidence.Relative.Reference != "" {
		out.document["ref_venue"] = e.Evidence.Relative.Reference
	}
	if reference.HourlyClose != nil {
		out.document["close_1h_price"] = *reference.HourlyClose
	}
	return out, nil
}

func (e evaluation) confidence() (out measured, err error) {
	primary := primaryOf(e.Snapshot)
	spot, err := e.spotOf(primary)
	if err != nil {
		return out, err
	}
	joint := e.SynchronizedOI(primary.Name, primary.Length, e.Snapshot.Perps())
	assessed, err := quality.Assess(e.Params, e.Snapshot, e.Evidence.Series, spot, joint, e.end)
	if err != nil {
		return out, err
	}
	out.observations, out.available = []any{}, map[string]bool{"": true}
	out.document, err = documentOf(assessed)
	if err != nil {
		return out, err
	}
	out.document["derivatives_classification_ready"], out.document["derivatives_classification_ready_reason"] = nil, notEstimable
	out.document["analysis_window"] = record.Record{
		"window": primary.Name, "start": timeprec.ISO(e.end.Add(-primary.Length)), "cutoff": timeprec.ISO(e.end),
	}
	return out, nil
}

func (e evaluation) depth() (out measured, err error) {
	window := model.FixedWindows()[0]
	books, err := liquidity.Compute(e.Params, liquidity.Scope{
		Window: window.Name, Start: e.end.Add(-window.Length), End: e.end, Evidence: e.Evidence.Liquidity,
	})
	if err != nil {
		return out, err
	}
	cadence := quality.CaptureCadence(e.Snapshot, model.SeriesBooks, quality.Series{})
	out.observations, out.stale = []any{}, len(books.PerVenue) == 0
	for _, v := range books.PerVenue {
		fresh := cadence.Seconds != nil && v.ObservedAt != nil && model.Seconds(e.end.Sub(*v.ObservedAt)) <= *cadence.Seconds
		seen := record.Record{
			"venue": v.Venue, "observed_at": nil, "cadence_s": optional(cadence.Seconds), "cadence_source": cadence.Source, "fresh": fresh,
		}
		if v.ObservedAt != nil {
			seen["observed_at"] = timeprec.ISO(*v.ObservedAt)
		}
		out.observations, out.stale = append(out.observations, seen), out.stale || !fresh
	}
	if out.stale {
		books.DepthUSD, books.SpreadRatio = nil, nil
	}
	out.document, err = documentOf(struct {
		Depth  *model.Dec `json:"aggregate_depth_p1_usd"`
		Before *model.Dec `json:"pre_event_depth_p1_usd"`
		Spread *float64   `json:"spread_ratio"`
	}{books.DepthUSD, books.PreDepthUSD, books.SpreadRatio})
	out.available = map[string]bool{
		"liq.spread_ratio":    books.SpreadRatio != nil,
		"liq.depth_p1_vs_pre": books.DepthUSD != nil && books.PreDepthUSD != nil && !books.PreDepthUSD.IsZero(),
	}
	return out, err
}

func (e evaluation) relative() (out measured, err error) {
	start, _ := e.Snapshot.Start()
	moved, err := relative.Compute(e.Params, relative.Scope{
		Snapshot: e.Snapshot, Registry: model.NewRegistry(e.Snapshot), Evidence: e.Evidence.Relative, Start: start, End: e.end,
	})
	if err != nil {
		return out, err
	}
	if e.Snapshot.AnchorTime() == nil {
		moved = withoutAnchor(moved)
	}
	event, _ := moved.Windows.Get(model.Event)
	out.observations = []any{}
	out.available = map[string]bool{"price.repricing_band": moved.RepricingBand != nil, "price.vs_anchor_pct": event.RawReturn != nil}
	out.document, err = documentOf(moved)
	return out, err
}

func withoutAnchor(r relative.Relative) relative.Relative {
	event, _ := r.Windows.Get(model.Event)
	event.RawReturn, r.RepricingBand = nil, nil
	r.Windows = append(model.Ordered[relative.Window]{}, r.Windows...).Set(model.Event, event)
	return r
}

func (e evaluation) state() (out measured, err error) {
	out.observations, out.available = []any{}, map[string]bool{"": true}
	if _, usable := e.Snapshot.Start(); !usable {
		out.document = record.Record{
			"move_class": Unknown, "divergence": record.Record{"state": Unknown}, "data_confidence": record.Record{"class": quality.Low},
		}
		return out, nil
	}
	m, err := Measure(e.Input, false)
	if err != nil {
		return out, err
	}
	s, err := m.Window(m.Primary)
	if err != nil {
		return out, err
	}
	spot, _ := m.Spots.Get(m.Primary)
	assessed, err := quality.Assess(e.Params, e.Snapshot, e.Evidence.Series, spot, s.Derivatives.Synchronized, e.end)
	if err != nil {
		return out, err
	}
	if !m.Anchored {
		m.Relative = withoutAnchor(m.Relative)
	}
	spots := append(model.Ordered[model.Spot]{}, m.Spots...)
	for i := range spots {
		if spots[i].Key != m.Primary {
			spots[i].Value.SizeProfile = nil
		}
	}
	out.document, err = documentOf(struct {
		Spot        model.Ordered[model.Spot] `json:"spot"`
		Derivatives any                       `json:"derivatives"`
		Liquidity   liquidity.Liquidity       `json:"liquidity"`
		Supply      quality.Supply            `json:"supply"`
		Relative    relative.Relative         `json:"relative"`
		Confidence  quality.Confidence        `json:"data_confidence"`
		Primary     string                    `json:"primary_window"`
		Selection
	}{
		spots, record.Object{{Key: "windows", Value: record.Object{{Key: m.Primary, Value: struct {
			model.Derivatives
			Features Features `json:"support_features"`
		}{s.Derivatives, s.Features}}}}},
		s.Liquidity, s.Supply, m.Relative, assessed, m.Primary, m.Select(s, assessed.Class),
	})
	books := record.Map(out.document, "liquidity")
	without(books, "observed_at", "coverage")
	for _, section := range []record.Record{books, record.Map(books, "elasticity"), record.Map(books, "replenishment"), record.Map(out.document, "supply")} {
		without(section, "window", "start", "cutoff")
	}
	return out, err
}
