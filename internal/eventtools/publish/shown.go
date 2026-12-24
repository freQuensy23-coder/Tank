package publish

import (
	"cmp"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const mostShown = 3

func (d *draft) shownEdges() []record.Record {
	mapped := d.snapshot.Event.Beneficiaries
	if mapped == nil || d.kind == rows.CardPartial || d.kind == rows.CardPreliminary {
		return []record.Record{}
	}
	if pinned := d.pinned(); d.kind == rows.CardUpdate && len(pinned) > 0 {
		return pinnedEdges(mapped.Edges, pinned)
	}
	least := ""
	if mapped.LeastRepriced != nil && mapped.LeastRepriced.EdgeID != nil {
		least = *mapped.LeastRepriced.EdgeID
	}
	ready := slices.DeleteFunc(slices.Clone(mapped.Edges), func(edge record.Record) bool {
		token := record.Str(edge, "token_id")
		return !eventdom.IsCurrent(edge) || !slices.Contains(mapped.AnalysisSet, token) || d.decided(token) == nil
	})
	return choose(ready, least)
}

func (d *draft) pinned() []string {
	if d.past.firstFull == nil {
		return nil
	}
	return d.past.firstFull.TokenIDs
}

func pinnedEdges(edges []record.Record, tokens []string) []record.Record {
	chosen := []record.Record{}
	for _, token := range tokens {
		var found record.Record
		for _, edge := range edges {
			if record.Str(edge, "token_id") == token && (found == nil || eventdom.IsCurrent(edge) && !eventdom.IsCurrent(found)) {
				found = edge
			}
		}
		if found != nil {
			chosen = append(chosen, found)
		}
	}
	return chosen
}

func place(edge record.Record, first string) int {
	if first != "" && record.Str(edge, "edge_id") == first {
		return 0
	}
	return 1
}

func choose(edges []record.Record, least string) []record.Record {
	exposure := func(edge record.Record) float64 { score, _ := record.Float(edge, "exposure_score"); return score }
	pick := func(wanted func(role string, edge record.Record) bool, first string) []record.Record {
		found := slices.DeleteFunc(slices.Clone(edges), func(edge record.Record) bool {
			return !wanted(record.Str(edge, "role"), edge)
		})
		slices.SortStableFunc(found, func(a, b record.Record) int {
			return cmp.Or(cmp.Compare(place(a, first), place(b, first)), cmp.Compare(exposure(b), exposure(a)))
		})
		return found
	}
	primaries := pick(func(role string, edge record.Record) bool {
		return role == "PRIMARY" && record.Truthy(edge["tradable"])
	}, "")
	secondaries := pick(func(role string, edge record.Record) bool {
		return role == "SECONDARY" && record.Truthy(edge["credible"])
	}, least)
	remaining := pick(func(role string, edge record.Record) bool {
		return record.Truthy(edge["tradable"]) &&
			(role == "LOSER" || role == "SECONDARY" && record.Truthy(edge["credible"]))
	}, "")
	chosen := []record.Record{}
	chosen = append(chosen, primaries[:min(1, len(primaries))]...)
	chosen = append(chosen, secondaries[:min(1, len(secondaries))]...)
	for _, edge := range remaining {
		if !slices.ContainsFunc(chosen, func(other record.Record) bool { return other["token_id"] == edge["token_id"] }) {
			chosen = append(chosen, edge)
			break
		}
	}
	return chosen[:min(mostShown, len(chosen))]
}
