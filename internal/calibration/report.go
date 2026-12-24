package calibration

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	leastItems, leastRepeats, leastCrossSource = 200, 30, 10

	filterRecall  = 0.95
	routingTarget = 0.90
)

type mistake struct {
	itemID              string
	predicted, expected string
	score               float64
}

type routing struct {
	cutoff               float64
	hits, wrong, missed  int
	precision, recall    *float64
	errors               []mistake
	precisionOK, recalls bool
}

func filterCutoff(items []*item) (float64, error) {
	var relevant []float64
	for _, row := range items {
		if row.relevant {
			relevant = append(relevant, row.score)
		}
	}
	if len(relevant) == 0 {
		return 0, refuse("No items labeled relevant")
	}
	best := 0.0
	for _, cutoff := range relevant {
		passed := 0
		for _, score := range relevant {
			if score >= cutoff {
				passed++
			}
		}
		if float64(passed) >= filterRecall*float64(len(relevant)) {
			best = max(best, cutoff)
		}
	}
	return best, nil
}

func measureRouting(items []*item, cutoff float64) routing {
	m := routing{cutoff: cutoff}
	for _, row := range items {
		if !row.routed {
			continue
		}
		best, bestScore := "", -1.0
		for _, c := range row.candidates {
			if c.score >= cutoff && c.score > bestScore {
				best, bestScore = c.eventID, c.score
			}
		}
		if best == row.expected {
			if best != "" {
				m.hits++
			}
			continue
		}
		if best != "" {
			m.wrong++
		}
		if row.expected != "" {
			m.missed++
		}
		m.errors = append(m.errors, mistake{row.id, best, row.expected, bestScore})
	}
	m.precision, m.recall = ratio(m.hits, m.wrong), ratio(m.hits, m.missed)
	m.precisionOK = m.precision != nil && *m.precision >= routingTarget
	m.recalls = m.recall != nil && *m.recall >= routingTarget
	return m
}

func ratio(hits, others int) *float64 {
	if hits+others == 0 {
		return nil
	}
	share := float64(hits) / float64(hits+others)
	return &share
}

func (m routing) f1() float64 {
	return float64(2*m.hits) / float64(max(1, 2*m.hits+m.wrong+m.missed))
}

func (m routing) document(withErrors bool) record.Object {
	document := record.Object{
		{Key: "cutoff", Value: m.cutoff}, {Key: "true_positive", Value: m.hits}, {Key: "false_positive", Value: m.wrong},
		{Key: "false_negative", Value: m.missed}, {Key: "precision", Value: m.precision}, {Key: "recall", Value: m.recall},
	}
	if !withErrors {
		return document
	}
	errors := make([]any, len(m.errors))
	for i, e := range m.errors {
		var score any
		if e.predicted != "" {
			score = e.score
		}
		errors[i] = record.Object{
			{Key: "item_id", Value: e.itemID}, {Key: "predicted", Value: named(e.predicted)}, {Key: "expected", Value: named(e.expected)},
			{Key: "predicted_score", Value: score},
		}
	}
	return append(document, record.Field{Key: "errors", Value: errors})
}

func named(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func routingCurve(items []*item) []routing {
	cutoffs := []float64{0}
	for _, row := range items {
		for _, c := range row.candidates {
			cutoffs = append(cutoffs, c.score)
		}
	}
	slices.Sort(cutoffs)
	cutoffs = slices.Compact(cutoffs)
	slices.Reverse(cutoffs)
	curve := make([]routing, len(cutoffs))
	for i, cutoff := range cutoffs {
		curve[i] = measureRouting(items, cutoff)
	}
	return curve
}

func selectRouting(curve []routing) *routing {
	var chosen *routing
	for i, m := range curve {
		if m.precisionOK && m.recalls && (chosen == nil || m.cutoff > chosen.cutoff) {
			chosen = &curve[i]
		}
	}
	return chosen
}

func bestMeasured(curve []routing) routing {
	best := curve[0]
	for _, m := range curve[1:] {
		if m.f1() > best.f1() || m.f1() == best.f1() && m.cutoff > best.cutoff {
			best = m
		}
	}
	return best
}

type totals struct {
	filtered, relevant, routed, repeats, cross, pairs int
	passed, reached, skipped, irrelevant              int
	sources                                           []string
}

func countItems(items []*item, cutoff float64) totals {
	var t totals
	add := func(counter *int, counted bool) {
		if counted {
			*counter++
		}
	}
	for _, row := range items {
		above := row.score >= cutoff
		add(&t.filtered, row.filtered)
		add(&t.relevant, row.relevant)
		add(&t.routed, row.routed)
		add(&t.repeats, row.expected != "")
		add(&t.cross, row.cross)
		add(&t.passed, row.relevant && above)
		add(&t.reached, row.relevant && (!row.filtered || above))
		add(&t.skipped, row.filtered && !row.relevant && !above)
		add(&t.irrelevant, row.filtered && !row.relevant)
		t.pairs += len(row.candidates)
		t.sources = append(t.sources, row.sourceID)
	}
	slices.Sort(t.sources)
	t.sources = slices.Compact(t.sources)
	return t
}

func reportOf(datasetID any, items []*item, generation record.Object) (record.Object, error) {
	cutoff, err := filterCutoff(items)
	if err != nil {
		return nil, err
	}
	t := countItems(items, cutoff)
	curve := routingCurve(items)
	chosen, best := selectRouting(curve), bestMeasured(curve)
	var selected, routed any
	if chosen != nil {
		selected, routed = chosen.cutoff, chosen.document(true)
	}
	checks := record.Object{
		{Key: "sample_minimums", Value: len(items) >= leastItems && t.repeats >= leastRepeats && t.cross >= leastCrossSource},
		{Key: "crypto_reach_full_analysis_95", Value: float64(t.reached) >= filterRecall*float64(t.relevant)},
		{Key: "routing_precision_recall_90", Value: chosen != nil},
	}
	status, reasons := "PASS", []any{}
	for _, check := range checks {
		if check.Value == false {
			status, reasons = "FAIL", append(reasons, check.Key)
		}
	}
	points := make([]any, len(curve))
	for i, m := range curve {
		points[i] = m.document(false)
	}
	return record.Object{
		{Key: "dataset_id", Value: datasetID}, {Key: "generation", Value: generation}, {Key: "status", Value: status},
		{Key: "rejection_reasons", Value: reasons},
		{Key: "counts", Value: record.Object{
			{Key: "items", Value: len(items)}, {Key: "filter_path_items", Value: t.filtered}, {Key: "relevant", Value: t.relevant},
			{Key: "routed_items", Value: t.routed}, {Key: "repeats", Value: t.repeats}, {Key: "cross_source_repeats", Value: t.cross},
			{Key: "candidate_pairs", Value: t.pairs}, {Key: "sources", Value: t.sources},
		}},
		{Key: "selected", Value: record.Object{{Key: "filter_cutoff", Value: cutoff}, {Key: "routing_cutoff", Value: selected}}},
		{Key: "routing_target_90_90_met", Value: chosen != nil}, {Key: "v0b_checks", Value: checks},
		{Key: "filter", Value: record.Object{
			{Key: "cutoff", Value: cutoff}, {Key: "relevant_passed", Value: t.passed}, {Key: "relevant", Value: t.relevant},
			{Key: "crypto_reaching_full_analysis", Value: t.reached}, {Key: "filter_path_irrelevant_skipped", Value: t.skipped},
			{Key: "filter_path_irrelevant", Value: t.irrelevant},
		}},
		{Key: "routing", Value: routed},
		{Key: "best_measured_routing", Value: record.Object{
			{Key: "cutoff", Value: best.cutoff}, {Key: "metrics", Value: best.document(true)}, {Key: "automatic_apply", Value: false},
		}},
		{Key: "routing_curve", Value: points},
	}, nil
}

func Summary(result record.Object) record.Object {
	var summary record.Object
	for _, key := range []string{"status", "counts", "selected", "routing_target_90_90_met", "rejection_reasons", "best_measured_routing"} {
		value, _ := result.Get(key)
		summary = append(summary, record.Field{Key: key, Value: value})
	}
	return summary
}
