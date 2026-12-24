package publish

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const staleGrade = "STALE"

type decided struct {
	analysis rows.Analysis
	document record.Record
}

type draft struct {
	now        time.Time
	kind       rows.CardKind
	args       record.Record
	snapshot   eventsdb.Snapshot
	derived    eventdom.Derived
	past       history
	event      record.Record
	frozen     record.Record
	assessment record.Record
	claims     []record.Record
	facts      []rows.Fact
	found      []rows.Contradiction
	decisions  []decided
	truths     []rows.Analysis
	trigger    *rows.Reading
}

func (d *draft) decided(token string) *decided {
	for i, one := range d.decisions {
		if one.analysis.TokenID == token {
			return &d.decisions[i]
		}
	}
	return nil
}

func (d *draft) documents(tokens []string) []record.Record {
	var chosen []record.Record
	for _, one := range d.decisions {
		if len(tokens) == 0 || slices.Contains(tokens, one.analysis.TokenID) {
			chosen = append(chosen, one.document)
		}
	}
	return chosen
}

func (s *Set) readDraft(
	ctx context.Context, q store.Querier, d *draft, call contracts.ToolCall,
) (err error) {
	eventID := d.snapshot.Event.EventID
	if d.derived.UntoldCalls, err = eventsdb.UntoldExpiredCalls(ctx, q, eventID); err != nil {
		return err
	}
	if d.derived.UntoldMilestones, err = eventsdb.UntoldMilestones(ctx, q, eventID); err != nil {
		return err
	}
	if d.kind != rows.CardPreliminary {
		if err := d.readTokens(ctx, q); err != nil {
			return err
		}
	}
	d.found = eventdom.Contradictions(d.snapshot)
	d.event = compute.WithPrecision(eventdom.EventView(d.snapshot, d.derived), d.snapshot.Event)
	d.markFreshness(call)
	d.frozen = record.CloneRecord(d.event)
	delete(d.frozen, "publication_trigger_freshness")
	d.frozen["decision_ids"] = d.decisionIDs()
	d.facts = []rows.Fact{}
	claims := []any{}
	for _, reading := range eventdom.Readings(d.snapshot) {
		for _, fact := range reading.Facts {
			if eventdom.IsOutcome(fact) {
				continue
			}
			view := eventdom.FactView(eventID, reading.ReadingID, fact)
			d.facts = append(d.facts, fact)
			d.claims, claims = append(d.claims, view), append(claims, view)
		}
	}
	d.event["claims"], d.event["contradictions"] = claims, contradictionViews(d.found)
	d.event["thresholds"] = s.Gen.Thresholds()
	return nil
}

func (d *draft) decisionIDs() []any {
	ids := make([]any, len(d.decisions))
	for i, one := range d.decisions {
		ids[i] = one.document["dec_id"]
	}
	return ids
}

func (d *draft) readTokens(ctx context.Context, q store.Querier) error {
	event := d.snapshot.Event
	active, err := compute.ManagedTokens(ctx, q, event.EventID)
	if err != nil {
		return err
	}
	analysed := eventdom.Mentioned(event)
	if event.Beneficiaries != nil {
		analysed = event.Beneficiaries.AnalysisSet
	}
	for _, token := range analysed {
		active[token] = true
	}
	for _, token := range slices.Sorted(maps.Keys(active)) {
		analysis, err := eventsdb.NewestDecision(ctx, q, event.EventID, token)
		if err != nil {
			return err
		}
		if analysis != nil {
			document := record.CloneRecord(analysis.Decision)
			document["token_id"] = token
			d.decisions = append(d.decisions, decided{analysis: *analysis, document: document})
		} else if analysis, err = eventsdb.NewestAnalysis(ctx, q, event.EventID, token); err != nil {
			return err
		}
		if analysis != nil {
			d.truths = append(d.truths, *analysis)
		}
	}
	return nil
}

func (d *draft) markFreshness(call contracts.ToolCall) {
	stage := d.snapshot.Event.Stage
	stale, supported := true, false
	for _, reading := range d.snapshot.Readings {
		if slices.ContainsFunc(reading.Facts, func(f rows.Fact) bool { return f.State != nil && *f.State == stage }) {
			supported = true
			stale = stale && reading.Freshness != nil && *reading.Freshness == staleGrade
		}
	}
	if supported && stale {
		d.event["publication_stage_freshness"] = staleGrade
	}
	if call.Trigger != "" && call.Trigger != contracts.NewItem && call.Trigger != contracts.ItemAdded {
		return
	}
	for _, reading := range slices.Backward(eventdom.Readings(d.snapshot)) {
		if call.ItemID != "" && reading.ItemID != call.ItemID {
			continue
		}
		d.trigger = &reading
		d.event["publication_trigger_freshness"] = nil
		if reading.Freshness != nil {
			d.event["publication_trigger_freshness"] = *reading.Freshness
		}
		return
	}
}

func (d *draft) missing() (truths, decisions []string) {
	truths, decisions = []string{}, []string{}
	for _, token := range slices.Compact(slices.Sorted(slices.Values(d.snapshot.Event.Beneficiaries.AnalysisSet))) {
		if !slices.ContainsFunc(d.truths, func(a rows.Analysis) bool { return a.TokenID == token }) {
			truths = append(truths, token)
		}
		if d.decided(token) == nil {
			decisions = append(decisions, token)
		}
	}
	return truths, decisions
}

func (d *draft) addMap() {
	mapped := d.snapshot.Event.Beneficiaries
	edges := []any{}
	if mapped != nil {
		for _, edge := range mapped.Edges {
			if eventdom.IsCurrent(edge) {
				edges = append(edges, compute.EdgeView(d.snapshot.Event.EventID, edge))
			}
		}
		layers := record.Record{}
		for name, layer := range mapped.Layers {
			note := ""
			if layer.Note != nil {
				note = *layer.Note
			}
			layers[name] = record.Record{"status": layer.Status, "edges": layer.Edges, "note": note}
		}
		view := record.Record{"layers": layers, "analysis_set": mapped.AnalysisSet, "cutoff": mapped.MappedAt}
		if mapped.NoCredibleSecondaryReason != nil {
			view["no_credible_secondary_reason"] = *mapped.NoCredibleSecondaryReason
		}
		if mapped.LeastRepriced != nil && mapped.LeastRepriced.EdgeID != nil {
			view["least_repriced_edge"] = *mapped.LeastRepriced.EdgeID
		}
		d.event["beneficiary_map"] = view
	}
	d.event["beneficiary_edges"] = edges
}

func (d *draft) input(shown []record.Record) contracts.CardInput {
	edges := make([]record.Record, len(shown))
	for i, edge := range shown {
		edges[i] = compute.EdgeView(d.snapshot.Event.EventID, edge)
	}
	truths := make([]record.Record, len(d.truths))
	for i, analysis := range d.truths {
		truths[i] = compute.TruthView(analysis)
	}
	return contracts.CardInput{
		Event: d.event, Assessment: d.assessment, Beneficiaries: edges, Decisions: d.documents(nil), MarketTruths: truths,
		Kind: string(d.kind), What: record.Str(d.args, "what"), Verdict: record.Str(d.args, "verdict"),
		Why: record.Strings(d.args, "why"), Unconfirmed: record.Str(d.args, "unconfirmed"),
	}
}
