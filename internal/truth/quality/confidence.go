package quality

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	High   = "HIGH"
	Medium = "MEDIUM"
	Low    = "LOW"

	conditionFreshness   = "freshness"
	conditionSpot        = "spot_coverage"
	conditionDerivatives = "derivatives_coverage"
)

type Shortfall struct {
	Reason string `json:"reason"`
}

type StaleField struct {
	Reason       string   `json:"reason"`
	Collection   string   `json:"collection"`
	InstrumentID string   `json:"instrument_id"`
	MetricFamily string   `json:"metric_family"`
	CadenceS     *float64 `json:"cadence_s"`
	Source       string   `json:"cadence_source"`
}

type Failure struct {
	Condition string `json:"condition"`
	*Shortfall
	*StaleField
	*FieldAge
}

type Confidence struct {
	Class               string    `json:"class"`
	Failed              []Failure `json:"failed"`
	Limiting            *Failure  `json:"limiting"`
	NativeCoverageReady bool      `json:"derivatives_native_coverage_ready"`
	ClassificationReady bool      `json:"derivatives_classification_ready"`
	Freshness           []Check   `json:"freshness"`
}

type requirement struct{ instrumentID, family, collection string }

func Assess(
	p model.Params, s model.Snapshot, series model.SeriesEvidence, spot model.Spot, synchronized *model.OIChange, end time.Time,
) (Confidence, error) {
	out := Confidence{Class: High, Failed: []Failure{}, NativeCoverageReady: true, ClassificationReady: true}
	covered := spot.Coverage.Complete >= p.MinSpotVenues
	if !covered || !model.IsTrue(spot.Coverage.ExactMajority) {
		out.Failed = append(out.Failed, Failure{Condition: conditionSpot, Shortfall: &Shortfall{model.Incomplete}})
	}
	if perps := s.Perps(); len(perps) > 0 {
		out.ClassificationReady = synchronized != nil && synchronized.ClassificationReady
		if !derivativesCovered(perps, series, synchronized) {
			out.NativeCoverageReady = false
			out.Failed = append(out.Failed, Failure{Condition: conditionDerivatives, Shortfall: &Shortfall{model.Incomplete}})
		}
	}
	for _, r := range requirements(s, spot.VenueNames()) {
		stale, err := staleField(s, series, r, end)
		if err != nil {
			return Confidence{}, err
		}
		if stale != nil {
			out.Failed = append(out.Failed, Failure{Condition: conditionFreshness, StaleField: stale})
		}
	}
	var err error
	if out.Freshness, err = Freshness(s, series, end); err != nil {
		return Confidence{}, err
	}
	for i, check := range out.Freshness {
		if !check.Fresh {
			out.Failed = append(out.Failed, Failure{Condition: conditionFreshness, FieldAge: &out.Freshness[i].FieldAge})
		}
	}
	if len(out.Failed) > 0 {
		out.Class, out.Limiting = Medium, &out.Failed[0]
	}
	if !covered {
		out.Class = Low
	}
	return out, nil
}

func derivativesCovered(perps []model.Instrument, series model.SeriesEvidence, synchronized *model.OIChange) bool {
	var volumes model.Ordered[float64]
	for _, r := range series.HealthOf(model.SeriesKlines, "") {
		at := slices.IndexFunc(perps, func(i model.Instrument) bool { return i.InstrumentID == r.InstrumentID })
		if at < 0 || r.USDVolume == nil {
			continue
		}
		known, _ := volumes.Get(perps[at].Venue)
		volumes = volumes.Set(perps[at].Venue, known+*r.USDVolume)
	}
	if synchronized == nil || len(volumes) == 0 {
		return false
	}
	var all, joined []float64
	for _, volume := range volumes {
		all = append(all, volume.Value)
		if slices.Contains(synchronized.Venues, volume.Key) {
			joined = append(joined, volume.Value)
		}
	}
	return model.SumFloats(joined) > model.SumFloats(all)/2
}

func requirements(s model.Snapshot, venues []string) []requirement {
	var required []requirement
	for _, i := range s.Own(nil) {
		switch {
		case !i.IsSpot():
			required = append(required,
				requirement{i.InstrumentID, "oi", model.SeriesOI}, requirement{i.InstrumentID, "funding", model.SeriesFunding})
		case slices.Contains(venues, i.Venue):
			required = append(required, requirement{i.InstrumentID, "aggressor", model.SeriesFlowBars},
				requirement{i.InstrumentID, "depth", model.SeriesBooks}, requirement{i.InstrumentID, "price", model.SeriesKlines})
		}
	}
	return required
}

func newestFirst(a, b model.SeriesHealth) int {
	at := func(r model.SeriesHealth) time.Time {
		if r.LastAt == nil {
			return time.Unix(0, 0)
		}
		return *r.LastAt
	}
	if order := at(b).Compare(at(a)); order != 0 {
		return order
	}
	if order := strings.Compare(b.MetricKey, a.MetricKey); order != 0 {
		return order
	}
	return strings.Compare(b.Kind, a.Kind)
}

func staleField(s model.Snapshot, series model.SeriesEvidence, r requirement, end time.Time) (*StaleField, error) {
	records := series.HealthOf(r.collection, r.instrumentID)
	latest := Series{InstrumentID: r.instrumentID}
	if len(records) > 0 {
		latest = seriesOf(slices.MinFunc(records, newestFirst))
	}
	cadence := CaptureCadence(s, r.collection, latest)
	var newest *time.Time
	fresh := false
	for _, h := range records {
		if h.ValidAt == nil {
			continue
		}
		if newest == nil || h.ValidAt.After(*newest) {
			newest = h.ValidAt
		}
		if r.collection == model.SeriesOI {
			if published := sourceInterval(s, seriesOf(h), *h.ValidAt); published != nil {
				fresh = fresh || !published.deadline.Before(end)
				continue
			}
		}
		fresh = fresh || inTime(*h.ValidAt, cadence, end)
	}
	if r.collection == model.SeriesKlines && newest != nil {
		mark, err := observedThrough(s, r.collection, r.instrumentID)
		if err != nil {
			return nil, err
		}
		if mark != nil && newest.Before(*mark) && !mark.After(end) {
			fresh = fresh || inTime(*mark, cadence, end)
		}
	}
	if fresh {
		return nil, nil
	}
	return &StaleField{model.Incomplete, r.collection, r.instrumentID, r.family, cadence.Seconds, cadence.Source}, nil
}

func inTime(at time.Time, cadence Cadence, end time.Time) bool {
	return cadence.Seconds != nil && !at.Add(secondsOf(*cadence.Seconds)).Before(end)
}
