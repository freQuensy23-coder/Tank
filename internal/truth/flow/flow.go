package flow

import (
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const venueDigits = 128

type Input struct {
	Params   model.Params
	Snapshot model.Snapshot
	Evidence model.Evidence
}

func venuesOf(p model.Params, rows []model.FlowWindow, start, end time.Time) ([]model.FlowVenue, []model.ExcludedVenue, error) {
	venues, excluded, err := model.FlowVenues(p, rows, start, end)
	if err != nil {
		return nil, nil, err
	}
	stored := byVenue(rows)
	for i := range venues {
		v, r := &venues[i], stored[venues[i].Venue]
		v.BuyQty, v.SellQty, v.SumSqQty = model.FromFloat(r.Buy), model.FromFloat(r.Sell), model.FromFloat(r.SumSq)
		v.VolumeNative, v.CVD = pydec.Add(v.BuyQty, v.SellQty, venueDigits), pydec.Sub(v.BuyQty, v.SellQty, venueDigits)
	}
	return venues, excluded, nil
}

func byVenue(rows []model.FlowWindow) map[string]model.FlowWindow {
	found := make(map[string]model.FlowWindow, len(rows))
	for _, r := range rows {
		found[r.Venue] = r
	}
	return found
}

func TickerVolumes(tickers []model.TickerVolume) map[string]*model.Dec {
	latest, volumes := map[string]time.Time{}, map[string]*model.Dec{}
	for _, t := range tickers {
		venue, _, _ := strings.Cut(t.InstrumentID, ":")
		if at, seen := latest[venue]; !seen || t.ObservedAt.After(at) {
			latest[venue], volumes[venue] = t.ObservedAt, t.VolumeNative
		}
	}
	return volumes
}

func share(part, whole int) *float64 {
	return model.Ratio(model.Ptr(pydec.FromInt(int64(part))), model.Ptr(pydec.FromInt(int64(whole))))
}

func twice(d model.Dec) model.Dec { return num.Add(d, d) }
