package model

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

const minutesPerBucket = 15

func TierUSD(p Params, buckets []VolumeBucket, venues []string) [3]*float64 {
	var sizes [3]*float64
	starts, found := []int64{}, map[int64]map[string]VolumeBucket{}
	for _, b := range buckets {
		start := b.BucketStart.UnixMicro()
		if found[start] == nil {
			found[start] = map[string]VolumeBucket{}
			starts = append(starts, start)
		}
		found[start][b.Venue] = b
	}
	var covered []float64
	for _, start := range starts {
		var volumes []float64
		for _, venue := range venues {
			b, seen := found[start][venue]
			if !seen || b.Minutes != minutesPerBucket || b.Incomplete != 0 || b.Missing != 0 {
				volumes = nil
				break
			}
			volumes = append(volumes, b.Notional)
		}
		if len(volumes) > 0 {
			covered = append(covered, SumFloats(volumes))
		}
	}
	if len(covered) == 0 {
		return sizes
	}
	average, err := num.FloatMean(covered)
	if err != nil {
		return sizes
	}
	scale, err := num.Div(FromFloat(average), p.ImpactTiersUSD[2])
	if err != nil {
		return sizes
	}
	scale = pydec.Min(pydec.FromInt(1), scale)
	for i, size := range p.ImpactTiersUSD {
		sizes[i] = Ptr(num.Float(num.Mul(size, scale)))
	}
	return sizes
}

func TierNotionals(p Params, volume VolumeEvidence, flow FlowEvidence, windows []Window, end time.Time) ([]Tiers, error) {
	tiers := make([]Tiers, len(windows))
	for i, w := range windows {
		complete, _, err := FlowVenues(p, FlowRows(flow.Spot, w.Name, false), end.Add(-w.Length), end)
		if err != nil {
			return nil, err
		}
		var venues []string
		for _, v := range complete {
			venues = append(venues, v.Venue)
		}
		slices.Sort(venues)
		tiers[i] = Tiers{Window: w.Name, USD: TierUSD(p, volume.Buckets, slices.Compact(venues))}
	}
	return tiers, nil
}
