package publish

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func inputNames() []string { return []string{"what", "verdict", "why", "unconfirmed"} }

func cardInputs(args record.Record) record.Record {
	given := record.Record{}
	for _, name := range inputNames() {
		given[name] = args[name]
	}
	return given
}

func contradiction(entry record.Record) record.Record {
	facts := record.List(entry, "fact_ids")
	identity, _ := record.Canonical([]any{entry["severity"], entry["token_id"], entry["text"], facts})
	return record.Record{
		"contradiction_id": identity, "type": entry["severity"], "token_id": entry["token_id"],
		"description": entry["text"], "evidence": facts,
	}
}

func contradictionViews(found []rows.Contradiction) []any {
	views := make([]any, len(found))
	for i, one := range found {
		var token any
		if one.TokenID != nil {
			token = *one.TokenID
		}
		views[i] = contradiction(record.Record{
			"severity": one.Severity, "token_id": token, "text": one.Text, "fact_ids": one.FactIDs,
		})
	}
	return views
}

func hasFatal(found []rows.Contradiction) bool {
	return slices.ContainsFunc(found, func(c rows.Contradiction) bool { return c.Severity == eventdom.SeverityFatal })
}

func frozenDecision(d decided) (rows.CardDecision, error) {
	frozen := rows.CardDecision{
		AnalysisID: d.analysis.AnalysisID, Action: record.Str(d.document, "action"),
		TrackingEnded: record.Truthy(d.document["tracking_ended"]), Actionable: true, Decision: d.document,
	}
	if actionable, given := record.Bool(d.document, "actionable"); given {
		frozen.Actionable = actionable
	}
	for _, price := range []struct {
		key    string
		target **pydec.Dec
	}{{"entry_ref_price", &frozen.EntryPrice}, {"invalidation_price", &frozen.InvalidationPrice}} {
		value := d.document[price.key]
		if value == nil {
			continue
		}
		parsed, err := pydec.Parse(record.PyStr(value))
		if err != nil {
			return frozen, err
		}
		*price.target = &parsed
	}
	return frozen, nil
}

func stored(evidence rows.CardEvidence) (record.Record, error) {
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	return record.DecodeRecord(store.CleanJSON(raw))
}

func withoutGate(evidence record.Record) record.Record {
	kept := maps.Clone(evidence)
	delete(kept, "gate")
	return kept
}

func sortedKeys(r record.Record) []string { return slices.Sorted(maps.Keys(r)) }
