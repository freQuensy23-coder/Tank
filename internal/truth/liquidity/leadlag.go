package liquidity

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	moverSpot    = "SPOT"
	moverPerp    = "PERP"
	simultaneous = "SIMULTANEOUS"
)

type LeadScope struct {
	Window      string
	Start, End  time.Time
	Instruments []model.Instrument
	Bars        []model.LeadLagBars
	RawReturn   *float64
	Direction   *string
	HasCohort   bool
}

func LeadLag(scope LeadScope) model.LeadLag {
	out := model.LeadLag{Window: scope.Window, Start: &scope.Start, Cutoff: &scope.End}
	out.FirstMover, out.Sequence = Sequence(scope.Instruments, scope.Bars)
	if scope.RawReturn != nil && scope.HasCohort {
		expected := model.DirectionNeutral
		if *scope.RawReturn > 0 {
			expected = model.DirectionBuy
		} else if *scope.RawReturn < 0 {
			expected = model.DirectionSell
		}
		out.SpotConfirmed = model.Ptr(scope.Direction != nil && *scope.Direction == expected)
	}
	return out
}

func Sequence(instruments []model.Instrument, bars []model.LeadLagBars) (mover string, exits []model.FirstExit) {
	exits = []model.FirstExit{}
	complete := true
	present, first := map[string]bool{}, map[string]*time.Time{}
	for _, r := range bars {
		at := slices.IndexFunc(instruments, func(i model.Instrument) bool { return i.InstrumentID == r.InstrumentID })
		if at < 0 {
			continue
		}
		market := moverPerp
		if instruments[at].IsSpot() {
			market = moverSpot
		}
		present[market] = true
		complete = complete && r.Usable
		if !r.Usable || r.FirstExitAt == nil {
			continue
		}
		exits = append(exits, model.FirstExit{Venue: instruments[at].Venue, Market: market, First: *r.FirstExitAt})
		if first[market] == nil || r.FirstExitAt.Before(*first[market]) {
			first[market] = r.FirstExitAt
		}
	}
	return firstMover(complete, present, first[moverSpot], first[moverPerp]), exits
}

func firstMover(complete bool, present map[string]bool, spot, perp *time.Time) string {
	switch {
	case !complete || spot == nil && perp == nil:
		return model.MoverUnknown
	case spot != nil && perp != nil:
		lead := perp.Sub(*spot)
		switch {
		case lead >= time.Minute:
			return moverSpot
		case lead <= -time.Minute:
			return moverPerp
		}
		return simultaneous
	case !present[moverSpot] || !present[moverPerp]:
		return model.MoverUnknown
	case spot != nil:
		return moverSpot
	}
	return moverPerp
}
