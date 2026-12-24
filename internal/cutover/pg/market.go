package pg

import (
	"cmp"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

var closings = []string{"EXIT", "EXPIRED"}

func (p *plan) planCalls() error {
	open := map[string]string{}
	for _, old := range p.old.calls {
		id := record.Str(old, "call_id")
		row := rows.Call{
			CallID: id, EventID: record.Str(old, "event_id"), TokenID: record.Str(old, "token_id"),
			CardVersion: int32(number(old, "opened_by_version")),
			EntryPrice:  price(old, "entry_ref_price"), InvalidationPrice: price(old, "invalidation_price"),
		}
		opened := moment(old, "opened_at")
		if opened == nil {
			p.refuse("ana.calls", id, "opened_at is missing")
			continue
		}
		row.OpenedAt = *opened
		alert := cardKey(record.Str(old, "opened_by_alert"), number(old, "opened_by_version"))
		at, ok := p.cardAt[alert]
		if !ok || p.cards[at].row.EventID != row.EventID {
			p.refuse("ana.calls", id, "card "+alert+" of its event does not exist")
			continue
		}
		if status := record.Str(old, "status"); status != "OPEN" {
			row.ClosedAt, row.ClosedBy = moment(old, "closed_at"), text(old, "closed_by")
			if row.ClosedAt == nil || row.ClosedBy == nil || !slices.Contains(closings, *row.ClosedBy) {
				p.refuse("ana.calls", id, "a closed call needs closed_at and closed_by EXIT or EXPIRED")
				continue
			}
		} else if other, taken := open[row.EventID+"\x00"+row.TokenID]; taken {
			p.refuse("ana.calls", id, "call "+other+" is open for the same event and token")
			continue
		} else {
			open[row.EventID+"\x00"+row.TokenID] = id
		}
		p.calls = append(p.calls, row)
	}
	return nil
}

func price(r record.Record, key string) *pydec.Dec {
	if r[key] == nil {
		return nil
	}
	value, err := pydec.Parse(scalar(r, key))
	if err != nil {
		return nil
	}
	return &value
}

func (p *plan) planBeneficiaries() error {
	refs := map[string]*eventdom.References{}
	of := func(eventID string) *eventdom.References {
		if refs[eventID] == nil {
			refs[eventID] = &eventdom.References{
				OpenCallTokens: map[string]bool{}, LiveWatchTokens: map[string]bool{}, CardTokens: map[string]bool{},
			}
		}
		return refs[eventID]
	}
	for _, call := range p.calls {
		if call.ClosedAt == nil {
			of(call.EventID).OpenCallTokens[call.TokenID] = true
		}
	}
	for _, watch := range p.watches {
		if watch.TokenID != nil {
			of(watch.EventID).LiveWatchTokens[*watch.TokenID] = true
		}
	}
	for _, card := range p.cards {
		for _, token := range card.row.TokenIDs {
			of(card.row.EventID).CardTokens[token] = true
		}
	}
	maps, edges := group(p.old.maps, "event_id"), group(p.old.edges, "event_id")
	for i := range p.events {
		event := &p.events[i]
		if len(maps[event.EventID]) == 0 {
			continue
		}
		newest := slices.MaxFunc(maps[event.EventID], func(a, b record.Record) int {
			return cmp.Compare(number(a, "map_version"), number(b, "map_version"))
		})
		mapped := beneficiaries(newest, edges[event.EventID], *of(event.EventID))
		event.Beneficiaries = &mapped
		*event = eventdom.WithTokens(*event, eventdom.Mentioned(*event))
	}
	return nil
}

func beneficiaries(newest record.Record, edges []record.Record, refs eventdom.References) rows.Beneficiaries {
	row := rows.Beneficiaries{
		MappedAt: record.Str(newest, "cutoff"), Layers: map[string]rows.Layer{},
		AnalysisSet:               list(record.Strings(newest, "analysis_set")),
		NoCredibleSecondaryReason: text(newest, "no_credible_secondary_reason"), AddedTokenIDs: []string{},
	}
	layers := record.Map(newest, "layers")
	for _, name := range sortedKeys(layers) {
		layer := record.Map(layers, name)
		row.Layers[name] = rows.Layer{
			Status: record.Str(layer, "status"), Edges: list(record.Strings(layer, "edges")), Note: text(layer, "note"),
		}
	}
	if edge, reason := text(newest, "least_repriced_edge"), record.Str(newest, "least_repriced_reason"); edge != nil || reason != "" {
		row.LeastRepriced = &rows.LeastRepriced{EdgeID: edge, Reason: reason}
	}
	version := number(newest, "map_version")
	last := map[string]int64{}
	for _, edge := range edges {
		if own := number(edge, "map_version"); own < version {
			token := record.Str(edge, "token_id")
			last[token] = max(last[token], own)
		}
	}
	var earlier rows.Beneficiaries
	for _, edge := range edges {
		own, kept := number(edge, "map_version"), without(edge, "event_id", "map_version")
		switch {
		case own == version:
			row.Edges = append(row.Edges, kept)
		case own < version && own == last[record.Str(edge, "token_id")]:
			earlier.Edges = append(earlier.Edges, kept)
		}
	}
	return eventdom.Retain(earlier, row, refs)
}

func (p *plan) planAnalyses() error {
	named := map[string]bool{}
	for _, card := range p.cards {
		for _, id := range card.row.AnalysisIDs {
			named[id] = true
		}
	}
	decided := map[string]record.Record{}
	for _, decision := range p.old.decisions {
		id := analysisOf(decision)
		if known, ok := decided[id]; !ok || !decidedAt(decision).Before(decidedAt(known)) {
			decided[id] = decision
		}
	}
	for _, truth := range p.old.truths {
		id := record.Str(truth, "mta_id")
		event := p.event(record.Str(truth, "event_id"))
		if !named[id] && (event == nil || event.Lifecycle != rows.LifecycleOpen) {
			p.leaveMany("ana.market_truth", "no card names the analysis and its event is not open")
			continue
		}
		if event == nil {
			p.refuse("ana.market_truth", id, "event "+record.Str(truth, "event_id")+" does not exist")
			continue
		}
		delete(named, id)
		row := rows.Analysis{AnalysisID: id, EventID: event.EventID, TokenID: record.Str(truth, "token_id")}
		p.analyses = append(p.analyses, plannedAnalysis{row: row, decision: record.Str(decided[id], "dec_id")})
	}
	for _, id := range sortedKeys(named) {
		p.refuse("ana.market_truth", id, "a card names this analysis, but it does not exist")
	}
	return nil
}

func analysisOf(decision record.Record) string {
	return textOr(decision, "mta_id", record.Str(decision, "market_truth_id"))
}

func decidedAt(decision record.Record) time.Time {
	if at := firstMoment(decision, "calculated_at", "cutoff"); at != nil {
		return *at
	}
	return time.Time{}
}

func fillAnalysis(row rows.Analysis, truth, decision record.Record) (rows.Analysis, string) {
	cutoff := moment(truth, "cutoff")
	if cutoff == nil {
		return row, "cutoff is missing"
	}
	row.Cutoff, row.CreatedAt = *cutoff, *firstMoment(truth, "assembled_at", "cutoff")
	row.MoveClass = text(truth, "move_class")
	if class, ok := record.Path(truth, "data_confidence", "class").(string); ok && class != "" {
		row.DataConfidence = &class
	}
	row.Build = textOr(truth, "code_version", unknown)
	row.Truth = without(truth)
	if decision == nil {
		return row, ""
	}
	action, at := record.Str(decision, "action"), decidedAt(decision)
	if action == "" || at.IsZero() {
		return row, "its decision " + record.Str(decision, "dec_id") + " has no action or no time"
	}
	row.Action, row.DecidedAt, row.Decision = &action, &at, without(decision)
	return row, ""
}
