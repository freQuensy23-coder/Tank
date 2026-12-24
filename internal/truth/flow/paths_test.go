package flow

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func paths(t *testing.T, in Input, window string, top []string, d model.Derivatives) (liquidity.Fragmentation, model.DispersionNormal) {
	t.Helper()
	var funded []string
	for _, v := range d.PerVenue {
		if v.Funding8h != nil {
			funded = append(funded, v.InstrumentID)
		}
	}
	found, normal, err := liquidity.Liquidity{}.Enriched(in.Params, liquidity.Context{
		Window: window, Evidence: in.Evidence, TopVenues: top, Dispersion8h: d.FundingDispersion8h, FundedPerps: funded,
	})
	if err != nil {
		t.Fatal(err)
	}
	return found.Fragmentation, normal
}

func flipsOf(t *testing.T, flips []model.FlowFlip, spot model.Spot) *bool {
	t.Helper()
	in := Input{Params: defaults(t), Evidence: model.Evidence{Flow: model.FlowEvidence{Flips: flips}}}
	found, _ := paths(t, in, spot.Window, spot.Top.Venues, model.Derivatives{})
	return found.TopSignFlips
}
