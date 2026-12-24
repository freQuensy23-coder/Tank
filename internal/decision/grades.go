package decision

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (r *reading) thesisGrade() string {
	event := r.in.Event
	if r.fatal || !r.credible {
		return "D"
	}
	if in(r.capture, "INDIRECT", "NARRATIVE_ONLY", "UNKNOWN") {
		return "C"
	}
	exposure := doc.First(r.in.Beneficiary, "exposure_score", "exposure_level")
	exposed := r.role == "PRIMARY" ||
		r.role == "SECONDARY" && (record.Equal(exposure, json.Number("8")) || record.Equal(exposure, json.Number("10")))
	state := enum(doc.First(event, "event_state", "state"), "UNKNOWN")
	if r.capture == "DIRECT" && exposed && in(r.class, "MAJOR", "STRUCTURAL_SHOCK") &&
		in(state, "APPROVED", "SIGNED", "DEPLOYED", "LIVE", "MONEY_FLOWING") &&
		record.Truthy(doc.First(event, "state_verified", "verified")) && !r.unresolved {
		return "A"
	}
	return "B"
}

func (r *reading) tradeGrade() string {
	switch {
	case r.data == "LOW" || in(r.move, "DISTRIBUTION", "LIQUIDITY_VACUUM") ||
		!r.loser() && r.selling && r.move != "PASSIVE_SPOT_ABSORPTION":
		return "D"
	case in(r.move, "PERP_LED_CHASE", "SHORT_SQUEEZE", "PRICE_MARKUP_FAKE_OI", "REAL_MARKET_FRAGMENTATION", "UNKNOWN") ||
		r.move == "SELL_SIDE_ABSORPTION" && !record.Truthy(r.in.MarketTruth["seller_exhaustion"]) ||
		r.band == "HEAVY" || r.crowded:
		return "C"
	case (in(r.move, "SPOT_LED_ACCUMULATION", "ORGANIC_MIXED") ||
		r.move == "PASSIVE_SPOT_ABSORPTION" && r.absorptionConfirmed) &&
		in(r.band, "NEGATIVE", "UNPRICED", "EARLY") && r.liquidity == "NORMAL" && r.data == "HIGH":
		return "A"
	}
	return "B"
}

func (r *reading) bias() string {
	switch {
	case r.data == "LOW" || r.move == "UNKNOWN" && in(r.capture, "NARRATIVE_ONLY", "UNKNOWN") && !r.shock():
		return "UNKNOWN"
	case in(r.move, "SHORT_SQUEEZE", "LIQUIDITY_VACUUM"),
		!r.loser() && (r.move == "DISTRIBUTION" || r.direction == "SELL" && r.breadth == "BROAD"),
		r.loser() && r.move == "SPOT_LED_ACCUMULATION":
		return "TWO_SIDED"
	case r.loser():
		return "BEARISH"
	case r.credible && r.band != "HEAVY" && (r.context != "STRESS" || r.shock()):
		return "BULLISH"
	}
	return "NEUTRAL"
}

func (r *reading) potential() string {
	early := in(r.band, "UNPRICED", "EARLY")
	tight := r.liquidity == "THIN" || r.compressed
	switch {
	case r.band == "HEAVY" || r.crowded:
		return "LOW"
	case r.shock() && early && tight:
		return "EXPLOSIVE"
	case r.shock() && early, r.class == "MAJOR" && early && (tight || r.squeezed):
		return "HIGH"
	case r.shock(), r.class == "MAJOR":
		return "MEDIUM"
	}
	return "LOW"
}

func (r *reading) horizon() (horizon, reason string) {
	switch r.move {
	case "SHORT_SQUEEZE", "LIQUIDITY_VACUUM":
		return "H1", "market override"
	case "PERP_LED_CHASE":
		return "H4", "market override"
	}
	assessment := r.in.Assessment
	start, ok := assessment["impact_start"]
	if !ok {
		start = record.Path(assessment, "impact_horizon", "impact_start")
	}
	impact := enum(start, "UNKNOWN")
	horizon = "H24"
	switch impact {
	case "NOW":
		horizon = "H4"
		if in(r.move, "SPOT_LED_ACCUMULATION", "ORGANIC_MIXED") {
			horizon = "H12"
		}
	case "DAYS":
		if !record.Truthy(assessment["all_dependencies_within_24h"]) {
			horizon = "D3"
		}
	case "WEEKS", "MONTHS", "YEARS":
		horizon = "D7"
	}
	return horizon, "impact start: " + impact
}

func (r *reading) action(thesis, trade, bias, potential string) (action, rule string) {
	if len(r.in.OpenCall) > 0 {
		return r.openCallAction(thesis, trade)
	}
	action, rule = r.entryAction(thesis, trade, bias, potential)
	if action == "START" && r.unresolved {
		return "WATCH_TO_START", "START_UNRESOLVED_GUARD"
	}
	return action, rule
}

func (r *reading) openCallAction(thesis, trade string) (action, rule string) {
	fired := map[string]bool{}
	for _, condition := range r.in.Conditions {
		if role, ok := condition["role"].(string); ok && condition["status"] == "FIRED" {
			fired[role] = true
		}
	}
	switch {
	case r.fatal || fired["INVALIDATION"]:
		return "EXIT", "B1"
	case trade == "D" || fired["DOWNGRADE"]:
		return "REDUCE", "B2"
	case fired["UPGRADE"] && trade == "A" && in(thesis, "A", "B") && r.band != "HEAVY":
		return "ADD", "B3"
	}
	return "HOLD", "B4"
}

func (r *reading) entryAction(thesis, trade, bias, potential string) (action, rule string) {
	strong := in(thesis, "A", "B")
	anchorLost, sellDowngrade := r.firedWatches()
	switch {
	case r.data == "LOW":
		return "WAIT", "A1"
	case r.shock() && r.role == "PRIMARY" && r.band == "HEAVY":
		return "DONT_CHASE", "A0"
	case r.loser() || bias == "BEARISH":
		return "WAIT", "A2"
	case thesis == "D":
		return "WAIT", "A3"
	case anchorLost:
		return "WAIT", "WATCH_ANCHOR_LOST"
	case sellDowngrade:
		return "WAIT", "WATCH_SELL_DOWNGRADE"
	case trade == "A" && strong && r.unresolved:
		return "WATCH_TO_START", "A6"
	case trade == "A" && strong:
		return "START", "A5"
	case trade == "A" && in(potential, "HIGH", "EXPLOSIVE"):
		return "START", "A7"
	case trade == "A":
		return "WAIT", "A8"
	case trade == "B" && strong:
		return "WATCH_TO_START", "A9"
	case trade == "B":
		return "WAIT", "A10"
	case strong && (r.band == "HEAVY" ||
		in(r.move, "PERP_LED_CHASE", "SHORT_SQUEEZE", "PRICE_MARKUP_FAKE_OI", "LIQUIDITY_VACUUM")):
		return "DONT_CHASE", "A11"
	}
	return "WAIT", "A12"
}

func (r *reading) firedWatches() (anchorLost, sellDowngrade bool) {
	for _, condition := range r.in.Conditions {
		if condition["status"] != "FIRED" {
			continue
		}
		expression := record.Map(condition, "expr")
		downgrade := condition["role"] == "DOWNGRADE"
		if (downgrade || condition["role"] == "INVALIDATION") &&
			expression["metric"] == "price.close_vs_level" && expression["op"] == "<" {
			anchorLost = true
		}
		for _, part := range doc.Records(expression, "all") {
			if downgrade && part["metric"] == "spot.cohort.direction" && part["value"] == "SELL" {
				sellDowngrade = true
			}
		}
	}
	return anchorLost, sellDowngrade
}
