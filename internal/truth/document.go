package truth

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
	"github.com/freQuensy23-coder/Tank/internal/truth/relative"
	"github.com/freQuensy23-coder/Tank/internal/truth/render"
)

const timePolicy = "SEMANTIC_MARKET_TIME_WITH_ASSEMBLY_AVAILABILITY"

type absentWindow struct {
	Window string     `json:"window"`
	Start  *time.Time `json:"start"`
	Cutoff time.Time  `json:"cutoff"`
	Reason string     `json:"reason"`
}

type windowDerivatives struct {
	model.Derivatives
	Window   string              `json:"window"`
	Start    *time.Time          `json:"start"`
	Cutoff   time.Time           `json:"cutoff"`
	Features *condition.Features `json:"support_features,omitempty"`
	Reason   string              `json:"reason,omitempty"`
}

type windowReadiness struct {
	Spot           bool `json:"spot_ready"`
	NativeOI       bool `json:"derivatives_native_ready"`
	Classification bool `json:"derivatives_classification_ready"`
	Depth          bool `json:"book_depth_ready"`
	Reference      bool `json:"reference_ready"`
}

func (r windowReadiness) complete() bool {
	return r.Spot && r.NativeOI && r.Classification && r.Depth && r.Reference
}

type readiness struct {
	Capture     any                            `json:"capture_status"`
	Backfills   []record.Object                `json:"backfill_runs"`
	Windows     model.Ordered[windowReadiness] `json:"windows"`
	Incomplete  []string                       `json:"incomplete_windows"`
	Primary     string                         `json:"primary_window"`
	PrimaryDone bool                           `json:"primary_window_ready"`
	Pending     bool                           `json:"prerequisite_pending"`
}

type confidence struct {
	quality.Confidence
	Readiness readiness `json:"capture_readiness"`
}

type analysisWindow struct {
	Window string    `json:"window"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}

type measurementContext struct {
	Cutoff      time.Time `json:"cutoff"`
	Inheritance string    `json:"window_inheritance"`
	Shape       string    `json:"shape_policy"`
	Precision   string    `json:"unknown_precision"`
	Time        string    `json:"time_policy"`
	Numbers     string    `json:"numeric_policy"`
}

type marketTruth struct {
	AssembledAt     any                       `json:"assembled_at"`
	TimePolicy      string                    `json:"time_policy"`
	TokenID         any                       `json:"token_id"`
	EventID         any                       `json:"event_id"`
	Cutoff          time.Time                 `json:"cutoff"`
	RequestedCutoff any                       `json:"requested_cutoff"`
	EventPublicAt   any                       `json:"event_public_at"`
	Primary         string                    `json:"primary_window"`
	AnalysisWindow  analysisWindow            `json:"analysis_window"`
	Facts           []string                  `json:"decisive_facts"`
	FactDetails     []render.Fact             `json:"decisive_fact_details"`
	FactsReason     *string                   `json:"decisive_facts_reason"`
	Detail          readiness                 `json:"detail"`
	Spot            model.Ordered[model.Spot] `json:"spot"`
	Derivatives     any                       `json:"derivatives"`
	Liquidity       any                       `json:"liquidity"`
	Supply          any                       `json:"supply"`
	Relative        relative.Relative         `json:"relative"`
	Confidence      confidence                `json:"data_confidence"`
	condition.Selection
	ConfigVersion any                `json:"config_version"`
	CodeVersion   any                `json:"code_version"`
	Context       measurementContext `json:"measurement_context"`
}

func document(in flow.Input) (record.Record, error) {
	m, err := condition.Measure(in, true)
	if err != nil {
		return nil, err
	}
	var primary condition.WindowState
	states := make([]condition.WindowState, len(m.Windows))
	for i, w := range m.Windows {
		if states[i], err = m.Window(w.Name); err != nil {
			return nil, err
		}
		if w.Name == m.Primary {
			primary = states[i]
		}
	}
	spot, _ := m.Spots.Get(m.Primary)
	assessed, err := quality.Assess(in.Params, in.Snapshot, in.Evidence.Series, spot, primary.Derivatives.Synchronized, m.End)
	if err != nil {
		return nil, err
	}
	if !m.Anchored {
		m.Relative = m.Relative.WithoutEvent()
		event, _ := m.Spots.Get(model.Event)
		event.Reason, event.Classification = model.Incomplete, model.SpotInsufficient
		m.Spots = m.Spots.Set(model.Event, event)
	}
	selected := m.Select(primary, assessed.Class)
	facts, err := render.Facts(render.Scope{
		WindowState: primary, End: m.End, TokenID: in.Snapshot.TokenID, Spot: spot, Relative: m.Relative, MoveClass: selected.MoveClass,
	})
	if err != nil {
		return nil, err
	}
	raw := in.Snapshot.Raw
	ready := readinessOf(m, states)
	result := marketTruth{
		AssembledAt: raw["assembled_at"], TimePolicy: timePolicy, TokenID: raw["token_id"], EventID: raw["event_id"], Cutoff: m.End,
		RequestedCutoff: first(raw, "requested_cutoff", "cutoff"), EventPublicAt: raw["event_public_at"], Primary: m.Primary,
		AnalysisWindow: analysisWindow{m.Primary, m.Start, m.End}, Facts: []string{}, FactDetails: facts,
		Detail: ready, Spot: m.Spots, Relative: m.Relative, Confidence: confidence{assessed, ready}, Selection: selected,
		ConfigVersion: first(raw, "config_version"), CodeVersion: first(raw, "code_version"),
		Context: measurementContext{
			Cutoff: m.End, Time: timePolicy,
			Inheritance: "Nearest enclosing explicit window; canonical map keys override; anchor is EVENT",
			Shape:       "Literal TDD §2 bare fields retained",
			Precision:   "Null with NOT_ESTIMABLE; no fabricated timestamp precision",
			Numbers: "Native quantities, USD amounts and funding rates use adaptive Decimal arithmetic (128-digit minimum), " +
				"serialized as decimal strings; dimensionless returns, beta, percentiles and ratios use FLOAT64 statistics; " +
				"significance compares CVD squared against four times sum of squares exactly",
		},
	}
	for _, fact := range facts {
		result.Facts = append(result.Facts, fact.Text)
	}
	if len(facts) < 2 {
		result.FactsReason = model.Ptr(model.Incomplete)
	}
	if result.Derivatives, result.Liquidity, result.Supply, err = sections(m, states); err != nil {
		return nil, err
	}
	shown, err := render.Plain(result)
	if err != nil {
		return nil, err
	}
	truth := shown.(record.Record)
	for _, section := range [...]string{"derivatives", "liquidity", "supply"} {
		shareNested(record.Map(truth, section), m.Primary)
	}
	if err := render.Companions(truth, raw, m.Primary); err != nil {
		return nil, err
	}
	return record.Clone(truth).(record.Record), nil
}

func shareNested(section record.Record, primary string) {
	for key, value := range record.Map(record.Map(section, "windows"), primary) {
		switch value.(type) {
		case record.Record, []any:
			section[key] = value
		}
	}
}

func first(raw record.Record, names ...string) any {
	for _, name := range names {
		if value, given := raw[name]; given {
			return value
		}
	}
	return "unversioned"
}

func sections(m condition.Measured, states []condition.WindowState) (derivatives, books, supply any, err error) {
	var byDerivatives, byBooks, bySupply record.Object
	for _, s := range states {
		d := windowDerivatives{Derivatives: s.Derivatives, Window: s.Name, Start: &s.Start, Cutoff: m.End, Features: &s.Features}
		var l, u any = s.Liquidity, s.Supply
		if s.Name == model.Event && !m.Anchored {
			bare := m.Input
			bare.Evidence.OI, bare.Evidence.Funding = model.OIEvidence{}, model.FundingEvidence{}
			unmeasured, err := bare.DerivativesTruth(s.Name, s.Start, m.End)
			if err != nil {
				return nil, nil, nil, err
			}
			d = windowDerivatives{Derivatives: unmeasured, Window: s.Name, Cutoff: m.End, Reason: model.Incomplete}
			absent := absentWindow{Window: s.Name, Cutoff: m.End, Reason: model.Incomplete}
			l, u = absent, absent
		}
		shown, err := derivativesDocument(d)
		if err != nil {
			return nil, nil, nil, err
		}
		byDerivatives = append(byDerivatives, record.Field{Key: s.Name, Value: shown})
		byBooks = append(byBooks, record.Field{Key: s.Name, Value: l})
		bySupply = append(bySupply, record.Field{Key: s.Name, Value: u})
	}
	for _, section := range []struct {
		target  *any
		windows record.Object
	}{{&derivatives, byDerivatives}, {&books, byBooks}, {&supply, bySupply}} {
		primary, _ := section.windows.Get(m.Primary)
		shown, err := model.Document(primary)
		if err != nil {
			return nil, nil, nil, err
		}
		*section.target = append(slices.Clone(shown.(record.Object)), record.Field{Key: "windows", Value: section.windows})
	}
	return derivatives, books, supply, nil
}

func derivativesDocument(d windowDerivatives) (record.Object, error) {
	shown, err := model.Document(d)
	if err != nil {
		return nil, err
	}
	out := shown.(record.Object)
	if joint, _ := out.Get("synchronized"); joint != nil {
		out = out.Set("synchronized", append(joint.(record.Object), record.Field{
			Key: "coverage", Value: liquidity.VenueList{Venues: d.Synchronized.Venues},
		}))
	}
	return out, nil
}

func readinessOf(m condition.Measured, states []condition.WindowState) readiness {
	out := readiness{Capture: m.Snapshot.Raw["capture_status"], Backfills: []record.Object{}, Incomplete: []string{}, Primary: m.Primary}
	if !record.Truthy(out.Capture) {
		out.Capture = record.Record{"status": condition.Unknown, "reason": "CAPTURE_STATUS_NOT_PROVIDED"}
	}
	status, _ := out.Capture.(record.Record)
	switch status["status"] {
	case "PENDING", "RUNNING", "PARTIAL", "FAILED":
		out.Pending = true
	}
	for _, item := range record.List(m.Snapshot.Raw, "backfill_runs") {
		run, _ := item.(record.Record)
		shown := record.Object{}
		for _, name := range [...]string{"status", "started_at", "finished_at", "anchor"} {
			shown = append(shown, record.Field{Key: name, Value: run[name]})
		}
		out.Backfills = append(out.Backfills, shown)
	}
	perps := len(m.Snapshot.Perps()) > 0
	for _, s := range states {
		spot, _ := m.Spots.Get(s.Name)
		joint, venues := s.Derivatives.Synchronized, s.Liquidity.PerVenue
		if s.Name == model.Event && !m.Anchored {
			joint, venues = nil, nil
		}
		ready := windowReadiness{
			Spot: spot.Classification != model.SpotInsufficient, NativeOI: !perps || joint != nil,
			Classification: !perps || joint != nil && joint.ClassificationReady,
			Depth: len(venues) > 0 && !slices.ContainsFunc(venues, func(v liquidity.Venue) bool {
				return v.BidDepthUSD == nil || v.AskDepthUSD == nil
			}),
			Reference: m.Relative.ReferenceVenue != nil && m.Relative.Anchor.Price != nil,
		}
		out.Windows = out.Windows.Set(s.Name, ready)
		if !ready.complete() {
			out.Incomplete = append(out.Incomplete, s.Name)
		}
	}
	out.PrimaryDone = !slices.Contains(out.Incomplete, m.Primary)
	return out
}
