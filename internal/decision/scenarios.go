package decision

import (
	"encoding/json"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type outlook struct{ base, upside, failure string }

func (r *reading) scenarios(bias string) (scenarios, reasons record.Record) {
	texts := r.outlook(bias)
	scenarios = record.Record{"base": texts.base, "upside": texts.upside, "failure": texts.failure}
	reasons = record.Record{}
	event := r.in.Event
	if record.Truthy(event["event_id"]) || record.Truthy(event["statement"]) {
		return scenarios, reasons
	}
	for name, text := range scenarios {
		if strings.Contains(pytext.CaseFold(record.PyStr(text)), "event") {
			scenarios[name] = nil
			reasons[name] = "no event premise"
		}
	}
	return scenarios, reasons
}

func completeVenues(v any) bool {
	switch v.(type) {
	case bool, int, int64, json.Number:
		return record.Truthy(v)
	}
	return false
}

func (r *reading) unclassified() outlook {
	flow, venues := "spot flow not classified", ""
	if r.direction != "UNKNOWN" && r.breadth != "UNKNOWN" {
		flow = "spot flow " + r.direction + " and " + r.breadth
	}
	if completeVenues(record.Path(r.spot, "coverage", "n_complete")) {
		venues = " on complete venues"
	}
	return outlook{
		"No classifiable move yet: " + flow + " in the primary window" + venues + ".",
		"Upgrade if spot turns BUY and BROAD with native OI within its normal range (spot-led buying).",
		"Thesis invalid if the event is denied.",
	}
}

func (r *reading) outlook(bias string) outlook {
	if r.data == "LOW" {
		return outlook{
			"UNKNOWN: market evidence incomplete.",
			"UNKNOWN until class and data resolve.",
			"Thesis invalid if the event is denied.",
		}
	}
	switch r.move {
	case "UNKNOWN":
		return r.unclassified()
	case "PERP_LED_CHASE":
		return outlook{
			"Chase risk persists while spot does not confirm.",
			"Move gains support if spot turns BUY and funding normalizes.",
			"Move unwinds if price loses the event anchor.",
		}
	case "PRICE_MARKUP_FAKE_OI":
		if r.direction == "BUY" {
			return outlook{
				"USD OI rose on price markup, not new positions; spot buying carries the move.",
				"Move gains support if native OI and spot volume rise with spot BUY.",
				"Move unwinds if price loses the event anchor.",
			}
		}
		return outlook{
			"USD OI rose on price markup, not new positions; spot does not confirm the move.",
			"Move gains support if spot turns BUY with native OI rising.",
			"Move unwinds if price loses the event anchor.",
		}
	case "SHORT_SQUEEZE":
		return outlook{
			"Squeeze persists while short covering dominates.",
			"Move extends if spot demand replaces covering.",
			"Move fades if covering ends without spot demand.",
		}
	case "LIQUIDITY_VACUUM":
		return outlook{
			"Thin depth keeps price unstable.",
			"Move gains support if depth recovers with spot BUY.",
			"Move reverses if depth stays depleted and demand fades.",
		}
	case "REAL_MARKET_FRAGMENTATION":
		return outlook{
			"Venue disagreement persists while gaps remain.",
			"Direction resolves if complete venues converge with spot BUY.",
			"Event move fades if venues converge lower.",
		}
	case "PASSIVE_SPOT_ABSORPTION":
		return outlook{
			"Divergence persists while price resists spot SELL.",
			"Move strengthens if refill persists and spot turns BUY.",
			"Move fails if depth depletes and price loses anchor.",
		}
	case "SELL_SIDE_ABSORPTION":
		return outlook{
			"Supply caps price while aggressive buyers meet refilling asks.",
			"Move extends if sellers exhaust and price responds.",
			"Move fades if supply persists and demand weakens.",
		}
	}
	if bias == "BEARISH" || r.move == "DISTRIBUTION" {
		return outlook{
			"Negative thesis persists with spot SELL.",
			"Recovery requires spot BUY and resolved negative evidence.",
			"Negative thesis fails if spot demand strengthens and event reverses.",
		}
	}
	return outlook{
		"Event move persists while spot supports price.",
		"Move extends if spot demand strengthens without crowding.",
		"Thesis fails on denial or loss of the event anchor.",
	}
}
