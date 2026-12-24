package decision

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type reading struct {
	in       contracts.DecisionInput
	relative record.Record
	spot     record.Record

	data, move, band, context, liquidity string
	direction, breadth                   string
	role, capture, class                 string
	certainty, classConfidence           string

	absorptionConfirmed, selling, crowded, squeezed, compressed, resilient bool
	fatal, unresolved, credible                                            bool
	alternatives                                                           []any
}

func (r *reading) shock() bool { return r.class == "STRUCTURAL_SHOCK" }
func (r *reading) loser() bool { return r.role == "LOSER" }

func in(value string, allowed ...string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}

func read(input contracts.DecisionInput) (*reading, error) {
	truth, assessment, event := input.MarketTruth, input.Assessment, input.Event
	relative, liquidity := record.Map(truth, "relative"), record.Map(truth, "liquidity")
	divergence := record.Map(truth, "divergence")
	r := &reading{
		in:           input,
		relative:     relative,
		data:         enum(record.Path(truth, "data_confidence", "class"), "LOW"),
		move:         enum(truth["move_class"], "UNKNOWN"),
		band:         enum(relative["repricing_band"], "UNKNOWN"),
		context:      enum(relative["market_context"], "UNKNOWN"),
		liquidity:    enum(liquidity["liquidity_state"], "UNKNOWN"),
		role:         enum(input.Beneficiary["role"], "UNKNOWN"),
		capture:      captureClass(input.Beneficiary, assessment),
		class:        enum(doc.First(assessment, "class", "ems_class"), "UNKNOWN"),
		alternatives: append(doc.List(divergence, "unresolved"), doc.List(truth, "alternatives")...),
	}
	r.absorptionConfirmed = in(enum(divergence["state"], "UNKNOWN"), "ABSORPTION_CONFIRMED", "CONFIRMED") ||
		doc.Is(truth["absorption_confirmed"], true)
	r.compressed = record.Path(liquidity, "vol_compression", "state") == "COMPRESSED"
	if err := r.readSpot(); err != nil {
		return nil, err
	}
	if err := r.readPositioning(); err != nil {
		return nil, err
	}
	if r.shock() {
		var err error
		if r.resilient, err = doc.Positive(record.Path(relative, "windows", "EVENT", "r_btc_adj")); err != nil {
			return nil, err
		}
	}
	r.fatal = event["lifecycle"] == "INVALIDATED"
	for _, contradiction := range append(doc.Records(event, "contradictions"), doc.Records(assessment, "contradictions")...) {
		if !record.Truthy(contradiction["resolved_at"]) {
			r.fatal = r.fatal || contradiction["type"] == "FATAL"
			r.unresolved = r.unresolved || contradiction["type"] == "UNRESOLVED"
		}
	}
	r.credible = r.isCredible()
	certainty, ok := assessment["certainty"]
	if !ok {
		certainty = event["certainty"]
	}
	r.certainty = enum(certainty, "LOW")
	switch {
	case r.move == "UNKNOWN":
		r.classConfidence = "LOW"
	case len(r.alternatives) > 0:
		r.classConfidence = "MEDIUM"
	default:
		r.classConfidence = enum(truth["class_confidence"], "HIGH")
	}
	return r, nil
}

func captureClass(beneficiary, assessment record.Record) string {
	if capture := record.Map(beneficiary, "capture"); capture != nil {
		return enum(doc.First(capture, "capture_class", "class"), "UNKNOWN")
	}
	for _, source := range []struct {
		row  record.Record
		keys []string
	}{{beneficiary, []string{"capture_class", "capture", "token_capture"}}, {assessment, []string{"capture_class", "capture"}}} {
		for _, key := range source.keys {
			if value, ok := source.row[key]; ok {
				return enum(value, "UNKNOWN")
			}
		}
	}
	return "UNKNOWN"
}

func (r *reading) isCredible() bool {
	b := r.in.Beneficiary
	if r.loser() {
		return doc.Is(b["thesis_link_credible"], true)
	}
	if !in(r.role, "PRIMARY", "SECONDARY") {
		return false
	}
	if credible, ok := b["credible"]; ok {
		return record.Truthy(credible)
	}
	return r.role == "PRIMARY" && record.Truthy(b["evidence"])
}

func (r *reading) readSpot() error {
	truth := r.in.MarketTruth
	r.spot = record.Map(record.Map(truth, "spot"), PrimaryWindow(truth))
	r.direction = enum(r.spot["direction"], "UNKNOWN")
	r.breadth = enum(r.spot["classification"], "UNKNOWN")
	majority := record.Path(r.spot, "exact_majority", "sell")
	if majority == nil {
		share := record.Path(r.spot, "cw_breadth", "sell")
		if !record.Truthy(share) {
			return nil
		}
		value, err := num.FromAny(share)
		if err != nil {
			return err
		}
		majority = value.Cmp(pydec.MustParse("0.5")) > 0
	}
	r.selling = r.direction == "SELL" && doc.Is(majority, true)
	return nil
}

func PrimaryWindow(truth record.Record) string {
	if window, ok := truth["primary_window"]; ok {
		return record.PyStr(window)
	}
	return "W4H"
}

func (r *reading) readPositioning() error {
	derivatives := record.Map(r.in.MarketTruth, "derivatives")
	positioning := doc.MapAt(derivatives, "windows", "W4H")
	if len(positioning) == 0 {
		positioning = derivatives
	}
	above, below := positioning["funding_vs_normal"] == "ABOVE", false
	for _, venue := range doc.Records(positioning, "per_venue") {
		above = above || venue["funding_vs_normal"] == "ABOVE"
		below = below || venue["funding_vs_normal"] == "BELOW"
	}
	sync := record.Map(positioning, "synchronized")
	growing := false
	if doc.Is(sync["native_beyond"], true) {
		var err error
		if growing, err = doc.Positive(sync["oi_native_chg_pct"]); err != nil {
			return err
		}
	}
	versus, ok := sync["native_oi_vs_normal"]
	if !ok {
		if versus, ok = sync["oi_native_vs_normal"]; !ok {
			versus = positioning["native_oi_vs_normal"]
		}
	}
	interestAbove := growing || versus == "ABOVE" ||
		doc.Is(sync["oi_native_up_beyond_normal"], true)
	r.crowded = above && interestAbove
	r.squeezed = below && interestAbove
	return nil
}

func (r *reading) confidence() (confidence string, limiting record.Record) {
	rank := map[string]int{"MEDIUM": 1, "HIGH": 2}
	inputs := [...]struct{ name, value string }{
		{"data", r.data}, {"certainty", r.certainty}, {"class", r.classConfidence},
	}
	lowest := inputs[0]
	for _, input := range inputs[1:] {
		if rank[input.value] < rank[lowest.value] {
			lowest = input
		}
	}
	limiting = record.Record{"input": nil, "text": nil}
	if lowest.value == "HIGH" {
		return lowest.value, limiting
	}
	limiting["input"] = lowest.name
	switch lowest.name {
	case "certainty":
		limiting["text"] = "Event certainty " + r.certainty + ": not confirmed by a HIGH-certainty source"
	case "class":
		limiting["text"] = r.classLimit()
	}
	return lowest.value, limiting
}

func (r *reading) classLimit() string {
	if r.move == "UNKNOWN" {
		return "Move class unresolved: no class eligible (UNKNOWN)"
	}
	if len(r.alternatives) == 0 {
		return "Move class confidence " + r.classConfidence
	}
	names := make([]string, 0, len(r.alternatives))
	for _, alternative := range r.alternatives {
		names = append(names, record.PyStr(alternative))
	}
	return "Move class has unresolved alternatives: " + strings.Join(names, ", ")
}
