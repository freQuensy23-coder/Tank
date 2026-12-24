package eventdom

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func Mentioned(e rows.Event) []string {
	mentioned := []string{}
	for _, token := range e.TokenIDs {
		if e.Assessment != nil && slices.Contains(e.Assessment.AddedTokenIDs, token) ||
			e.Beneficiaries != nil && slices.Contains(e.Beneficiaries.AddedTokenIDs, token) {
			continue
		}
		mentioned = append(mentioned, token)
	}
	return mentioned
}

func WithTokens(e rows.Event, mentioned []string) rows.Event {
	all := appendMissing([]string{}, mentioned)
	named := slices.Clone(all)
	if e.Assessment != nil {
		assessment := *e.Assessment
		assessment.AddedTokenIDs = added(assessment.CaptureChains, named)
		all = appendMissing(all, assessment.AddedTokenIDs)
		e.Assessment = &assessment
	}
	if e.Beneficiaries != nil {
		beneficiaries := *e.Beneficiaries
		beneficiaries.AddedTokenIDs = added(beneficiaries.Edges, named)
		all = appendMissing(all, beneficiaries.AddedTokenIDs)
		e.Beneficiaries = &beneficiaries
	}
	e.TokenIDs = all
	return e
}

func added(entries []record.Record, mentioned []string) []string {
	tokens := []string{}
	for _, entry := range entries {
		token := record.Str(entry, "token_id")
		if token != "" && !slices.Contains(mentioned, token) {
			tokens = appendMissing(tokens, []string{token})
		}
	}
	return tokens
}

func appendMissing(tokens, more []string) []string {
	for _, token := range more {
		if !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func IsCurrent(edge record.Record) bool {
	return edge["current"] != false
}

func Retain(old, next rows.Beneficiaries, refs References) rows.Beneficiaries {
	edges := make([]record.Record, 0, len(next.Edges))
	listed := map[string]bool{}
	for _, edge := range next.Edges {
		kept := record.CloneRecord(edge)
		kept["current"] = true
		edges = append(edges, kept)
		listed[record.Str(edge, "token_id")] = true
	}
	for _, edge := range old.Edges {
		token := record.Str(edge, "token_id")
		if token == "" || listed[token] || !refs.names(token) {
			continue
		}
		kept := record.CloneRecord(edge)
		kept["current"] = false
		edges = append(edges, kept)
	}
	next.Edges = edges
	return next
}

type repriced struct {
	rank               int
	percentile, weight float64
	edgeID             string
}

func LeastRepriced(b rows.Beneficiaries, newest map[string]rows.Analysis) rows.LeastRepriced {
	var candidates []repriced
	for _, edge := range b.Edges {
		analysis, known := newest[record.Str(edge, "token_id")]
		if !known || !IsCurrent(edge) || !record.Truthy(edge["credible"]) {
			continue
		}
		if record.Path(analysis.Truth, "liquidity", "liquidity_state") != "NORMAL" {
			continue
		}
		relative := record.Map(analysis.Truth, "relative")
		rank := slices.Index([]string{"NEGATIVE", "UNPRICED", "EARLY", "SUBSTANTIAL", "HEAVY"}, record.Str(relative, "repricing_band"))
		event, _ := record.Path(relative, "windows", "EVENT").(record.Record)
		percentile, measured := record.Float(event, "pctile")
		if rank < 0 || !measured || math.IsNaN(percentile) {
			continue
		}
		exposure, _ := record.Float(edge, "exposure_score")
		candidates = append(candidates, repriced{rank, percentile, -exposure, record.Str(edge, "edge_id")})
	}
	if len(candidates) == 0 {
		return rows.LeastRepriced{Reason: "No credible beneficiary has complete repricing and NORMAL liquidity evidence"}
	}
	least := slices.MinFunc(candidates, func(a, b repriced) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.percentile, b.percentile),
			cmp.Compare(a.weight, b.weight), strings.Compare(a.edgeID, b.edgeID))
	})
	return rows.LeastRepriced{
		EdgeID: &least.edgeID,
		Reason: "Lowest repricing band, event percentile, then highest exposure among credible NORMAL-liquidity beneficiaries",
	}
}
