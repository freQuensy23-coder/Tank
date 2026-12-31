package pipeline

import (
	"cmp"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const mostSubjects = 2

func (v *Views) Subjects(item rows.Item) []contracts.Subject {
	whole := v.Item(item)
	title := v.Item(item)
	for _, name := range []string{"text", "body", "quoted"} {
		delete(title, name)
	}
	var found []contracts.Subject
	named := v.registry.identities(title)
	for _, subject := range v.registry.subjects(named) {
		subject.InTitle = true
		found = append(found, subject)
	}
	for _, subject := range v.registry.subjects(v.registry.identities(whole)) {
		if !named[subject.EntityID] {
			found = append(found, subject)
		}
	}
	return found[:min(len(found), mostSubjects)]
}

func (r registry) subjects(identities map[string]bool) []contracts.Subject {
	var found []contracts.Subject
	for _, row := range r.entities {
		if !identities[row.id] {
			continue
		}
		subject := contracts.Subject{EntityID: row.id, Name: r.names[row.id]}
		for _, token := range r.tokens {
			if token.entity == row.id {
				subject.TokenIDs = append(subject.TokenIDs, token.id)
			}
		}
		found = append(found, subject)
	}
	slices.SortStableFunc(found, func(a, b contracts.Subject) int {
		return cmp.Compare(min(len(b.TokenIDs), 1), min(len(a.TokenIDs), 1))
	})
	return found
}
