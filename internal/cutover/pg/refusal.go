package pg

import "strings"

type Refusal struct {
	Findings []Finding
}

func refusal(findings []Finding) error { return &Refusal{Findings: findings} }

func (r *Refusal) Error() string {
	lines := []string{"The old database holds rows that cannot be converted:"}
	for _, finding := range r.Findings {
		lines = append(lines, finding.Table+" "+finding.ID+": "+finding.Reason)
	}
	return strings.Join(lines, "\n")
}

func (r *Refusal) ErrorKind() string { return "CutoverRefused" }
