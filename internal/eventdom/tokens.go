package eventdom

import (
	"slices"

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
