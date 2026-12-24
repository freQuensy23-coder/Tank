package flow

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	minutePrecision = "BUCKET(60s)"
	shortestEvent   = 15 * time.Minute
	longestEvent    = model.Day
)

type SpotWindows struct {
	Spots   model.Ordered[model.Spot]
	Windows []model.Window
	Primary string
}

func PrimaryWindow(anchored bool, start, end time.Time) string {
	if length := end.Sub(start); anchored && length >= shortestEvent && length <= longestEvent {
		return model.Event
	}
	return model.W4H
}

func (in Input) SpotWindows(start, end time.Time) (SpotWindows, error) {
	w := SpotWindows{
		Windows: model.AssessmentWindows(start, end), Primary: PrimaryWindow(in.Snapshot.AnchorTime() != nil, start, end),
	}
	tickers := TickerVolumes(in.Evidence.Series.Tickers)
	for _, window := range w.Windows {
		from := end.Add(-window.Length)
		spot, err := SpotTruth(in.Params, model.FlowRows(in.Evidence.Flow.Spot, window.Name, false), tickers, from, end)
		if err != nil {
			return SpotWindows{}, err
		}
		spot.Window, spot.Start, spot.Cutoff = window.Name, from, end
		if len(spot.Venues) > 0 {
			spot.ObservedAt, spot.Precision = &end, model.Ptr(minutePrecision)
		}
		spot.SizeProfile = in.SizeProfile(spot)
		w.Spots = w.Spots.Set(window.Name, spot)
	}
	cohort := commonVenues(w.Spots)
	for i, window := range w.Windows {
		spot := &w.Spots[i].Value
		var err error
		if spot.CompositeCohort, err = in.cohortFlow(*spot, cohort, window, end); err != nil {
			return SpotWindows{}, err
		}
	}
	CompareCohorts(in.Params, w.Spots)
	return w, nil
}

func commonVenues(spots model.Ordered[model.Spot]) []string {
	common := spots[0].Value.VenueNames()
	for _, other := range spots[1:] {
		common = shared(common, other.Value.VenueNames())
	}
	return common
}

func shared(left, right []string) []string {
	common := []string{}
	for _, venue := range left {
		if slices.Contains(right, venue) {
			common = append(common, venue)
		}
	}
	return common
}

func among(venues []model.FlowVenue, cohort []string) []model.FlowVenue {
	var chosen []model.FlowVenue
	for _, v := range venues {
		if slices.Contains(cohort, v.Venue) {
			chosen = append(chosen, v)
		}
	}
	return chosen
}

type cohortShare struct {
	flow     model.CompositeFlow
	share    *float64
	majority *bool
	valid    bool
}

func cohortOf(p model.Params, spot model.Spot, cohort []string) cohortShare {
	c := cohortShare{flow: model.ComposeFlow(p, among(spot.Venues, cohort))}
	c.share = model.Ratio(c.flow.Volume, spot.CompositeMax.Volume)
	c.majority = model.StrictMajority(c.flow.Volume, spot.CompositeMax.Volume)
	c.valid = len(cohort) >= p.MinSpotVenues && model.IsTrue(c.majority)
	return c
}

func (in Input) cohortFlow(spot model.Spot, cohort []string, window model.Window, end time.Time) (*model.CohortFlow, error) {
	c := cohortOf(in.Params, spot, cohort)
	if !c.valid {
		return nil, nil
	}
	found := &model.CohortFlow{
		CVD: c.flow.CVD, Volume: c.flow.Volume, BuyShare: c.flow.BuyShare, BuySellRatio: c.flow.BuySellRatio,
		Venues: c.flow.Venues, Sign: c.flow.Sign, Cohort: cohort, ShareOfMax: c.share, ShareMajority: c.majority,
	}
	before, _, err := venuesOf(
		in.Params, model.FlowRows(in.Evidence.Flow.Spot, window.Name, true), end.Add(-2*window.Length), end.Add(-window.Length),
	)
	if err != nil {
		return nil, err
	}
	if before = among(before, cohort); len(before) == len(cohort) {
		volume := model.Zero()
		for _, v := range before {
			volume = num.Add(volume, v.VolumeNative)
		}
		found.Velocity = model.Ratio(found.Volume, &volume)
	}
	return found, nil
}

func CompareCohorts(p model.Params, spots model.Ordered[model.Spot]) {
	for i := range spots {
		left := &spots[i].Value
		left.CohortConsistent, left.CohortComparisons = model.Ordered[bool]{}, model.Ordered[model.CohortComparison]{}
		for j, right := range spots {
			if i == j {
				continue
			}
			cohort := shared(left.VenueNames(), right.Value.VenueNames())
			slices.Sort(cohort)
			current := cohortOf(p, *left, cohort)
			comparison := model.CohortComparison{Cohort: cohort, ShareOfMax: current.share, ShareMajority: current.majority}
			if current.valid {
				comparison.Current = &current.flow
				comparison.Other = model.Ptr(model.ComposeFlow(p, among(right.Value.Venues, cohort)))
			} else {
				comparison.Reason = model.Ptr(model.NotCohortConsistent)
			}
			left.CohortConsistent = left.CohortConsistent.Set(right.Key, current.valid)
			left.CohortComparisons = left.CohortComparisons.Set(right.Key, comparison)
		}
	}
}
