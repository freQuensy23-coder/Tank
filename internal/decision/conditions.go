package decision

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func expr(metric, op string, value any) record.Record { return repeated(metric, op, value, "1") }

func twice(metric, op string, value any) record.Record { return repeated(metric, op, value, "2") }

func repeated(metric, op string, value any, count json.Number) record.Record {
	return record.Record{
		"metric":  metric,
		"window":  "W1H",
		"op":      op,
		"value":   value,
		"persist": record.Record{"count": count, "unit": "consecutive_windows"},
	}
}

type watch struct {
	role, text  string
	expressions []any
}

func newWatch(role, text string, expressions ...any) *watch {
	return &watch{role: role, text: text, expressions: expressions}
}

func (w *watch) record(id string) record.Record {
	expression := w.expressions[0]
	if len(w.expressions) > 1 {
		expression = record.Record{"all": w.expressions}
	}
	return record.Record{"cond_id": id, "role": w.role, "human_text": w.text, "expr": expression, "status": "ARMED"}
}

func belowAnchor(anchor any) *watch {
	return newWatch("DOWNGRADE", "Hourly close below the anchor price; WAIT.",
		expr("price.close_vs_level", "<", record.PyStr(anchor)))
}

func (e *Engine) conditions(r *reading, action, rule string) ([]any, error) {
	anchor := record.Path(r.relative, "anchor", "ref_price")
	watches := []*watch{r.upgrade(action, rule), r.downgrade(action, anchor)}
	if action == "WATCH_TO_START" && len(r.in.OpenCall) == 0 && anchor != nil {
		watches = append(watches, belowAnchor(anchor))
	}
	level, err := r.invalidationLevel(anchor)
	if err != nil {
		return nil, err
	}
	if level != nil {
		watches = append(watches, newWatch("INVALIDATION", "Hourly close below the event invalidation level.",
			expr("price.close_vs_level", "<", level)))
	}
	watches = append(watches, newWatch("INVALIDATION", "A fatal contradiction invalidates the thesis.",
		expr("event.contradiction_fatal", "==", true)))
	var out []any
	for _, w := range watches {
		if w != nil {
			out = append(out, w.record(e.deps.IDs.NewID("CND")))
		}
	}
	return out, nil
}

func (r *reading) upgrade(action, rule string) *watch {
	buying := expr("spot.cohort.direction", "==", "BUY")
	switch {
	case action == "WAIT" && rule == "A1":
		return newWatch("UPGRADE", "Data confidence becomes HIGH; re-grade.", expr("dc.class", "==", "HIGH"))
	case action == "WAIT":
		return newWatch("UPGRADE",
			"Data HIGH and the move class resolves to spot-led buying (aggressor side and price response checked) or organic mixed.",
			expr("dc.class", "==", "HIGH"),
			expr("mt.move_class", "in", []any{"SPOT_LED_ACCUMULATION", "ORGANIC_MIXED"}))
	case action != "DONT_CHASE":
		return newWatch("UPGRADE",
			"Spot BUY with most volume buying for two consecutive hourly windows and native OI not above normal.",
			twice("spot.cohort.direction", "==", "BUY"),
			twice("spot.cohort.cwb_buy", ">", 0.5),
			expr("deriv.native_oi_vs_normal", "in", []any{"WITHIN", "BELOW"}))
	case r.move == "LIQUIDITY_VACUUM":
		return newWatch("UPGRADE", "Depth above half its pre-event level and spot BUY.",
			expr("liq.depth_p1_vs_pre", ">", 0.5), buying)
	case r.band == "HEAVY":
		return newWatch("UPGRADE", "Repricing returns to EARLY with spot BUY maintained.",
			expr("price.repricing_band", "==", "EARLY"), buying)
	}
	return newWatch("UPGRADE", "Spot BUY with most volume buying while funding is not above normal.",
		buying, expr("spot.cohort.cwb_buy", ">", 0.5), expr("deriv.funding_vs_normal", "!=", "ABOVE"))
}

func (r *reading) downgrade(action string, anchor any) *watch {
	if action == "DONT_CHASE" {
		if r.move == "LIQUIDITY_VACUUM" || r.band == "HEAVY" || anchor == nil {
			return nil
		}
		return belowAnchor(anchor)
	}
	selling := twice("spot.cohort.direction", "==", "SELL")
	majority := twice("spot.cohort.cwb_sell", ">", 0.5)
	if len(r.in.OpenCall) > 0 {
		return newWatch("DOWNGRADE",
			"Spot cohort BROAD SELL with most volume selling for two consecutive hourly windows; REDUCE.",
			selling, majority, twice("spot.classification", "==", "BROAD"))
	}
	return newWatch("DOWNGRADE", "Spot SELL with most volume selling for two consecutive hourly windows.", selling, majority)
}

func (r *reading) invalidationLevel(anchor any) (any, error) {
	if level := r.in.OpenCall["invalidation_price"]; level != nil {
		return level, nil
	}
	if anchor == nil {
		return nil, nil
	}
	entry := anchor
	for _, candidate := range []any{record.Path(r.relative, "windows", "EVENT", "entry_ref_price"), r.relative["entry_ref_price"]} {
		if candidate != nil {
			entry = candidate
			break
		}
	}
	anchorPrice, err := num.FromAny(anchor)
	if err != nil {
		return nil, err
	}
	entryPrice, err := num.FromAny(entry)
	if err != nil {
		return nil, err
	}
	return pydec.Min(anchorPrice, entryPrice).String(), nil
}
