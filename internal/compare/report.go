package compare

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

const longestValue = 400

type Report struct {
	Rows        map[int]int  `json:"rows_compared"`
	Unexplained []Difference `json:"unexplained"`
	Waiting     []Difference `json:"waiting_for_a_decision"`
	Accepted    []Difference `json:"accepted"`
	Hits        []Hits       `json:"allow_list"`
	Findings    []Hits       `json:"findings"`
	Unused      []Rule       `json:"unused_entries"`
}

type Pair struct {
	Name       string
	Old, Fresh *Document
}

func Compare(pairs []Pair, allow, findings *AllowList) *Report {
	r := &Report{Rows: map[int]int{}}
	for _, pair := range pairs {
		for _, l := range lists() {
			r.Rows[l.level] += len(pair.Old.Rows(l.name))
		}
		unexplained, accepted := allow.Apply(Diff(pair.Name, pair.Old, pair.Fresh))
		unexplained, waiting := findings.Apply(unexplained)
		r.Unexplained, r.Waiting = append(r.Unexplained, unexplained...), append(r.Waiting, waiting...)
		r.Accepted = append(r.Accepted, accepted...)
	}
	r.Hits, r.Findings, r.Unused = allow.Hits(), findings.Hits(), append(allow.Unused(), findings.Unused()...)
	return r
}

type group struct {
	first Difference
	count int
}

func grouped(found []Difference) []group {
	var groups []group
	for _, d := range found {
		i := slices.IndexFunc(groups, func(g group) bool {
			return g.first.Level == d.Level && g.first.Path == d.Path && g.first.Kind == d.Kind && g.first.Entry == d.Entry
		})
		if i < 0 {
			groups, i = append(groups, group{first: d}), len(groups)
		}
		groups[i].count++
	}
	slices.SortStableFunc(groups, func(a, b group) int {
		return cmp.Or(cmp.Compare(a.first.Level, b.first.Level), strings.Compare(a.first.Path, b.first.Path))
	})
	return groups
}

func (r *Report) Write(out io.Writer) error {
	b := &strings.Builder{}
	for _, l := range lists() {
		level := l.level
		fmt.Fprintf(b, "level %d: %d rows, %d unexplained, %d waiting for a decision, %d accepted\n", level, r.Rows[level],
			countLevel(r.Unexplained, level), countLevel(r.Waiting, level), countLevel(r.Accepted, level))
	}
	b.WriteString("\nUnexplained differences\n")
	for _, g := range grouped(r.Unexplained) {
		d := g.first
		fmt.Fprintf(b, "%d %s %s x%d [%s: %s]\n    old %s\n    new %s\n", d.Level, d.Kind, d.Path, g.count, d.Case, d.Row,
			shortened(d.Old), shortened(d.New))
	}
	b.WriteString("\nFindings that wait for a decision\n")
	for _, hit := range r.Findings {
		if hit.Count > 0 {
			fmt.Fprintf(b, "%s %s x%d %s: %s\n", hit.ID, hit.Verdict, hit.Count, hit.Path, hit.Reason)
		}
	}
	b.WriteString("\nAccepted differences\n")
	for _, hit := range r.Hits {
		if hit.Path != "" && hit.Count > 0 {
			fmt.Fprintf(b, "%d x%d %s: %s\n", hit.Number, hit.Count, hit.Path, hit.Reason)
		}
	}
	b.WriteString("\nEntries without a hit\n")
	for _, one := range r.Unused {
		fmt.Fprintf(b, "%s %s: %s\n", one.label(), one.Path, one.Reason)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func countLevel(found []Difference, level int) int {
	n := 0
	for _, d := range found {
		if d.Level == level {
			n++
		}
	}
	return n
}

func shortened(value any) string {
	text := []rune(canonical(value))
	if len(text) > longestValue {
		return string(text[:longestValue]) + "..."
	}
	return string(text)
}

func (r *Report) save(path string) error {
	text, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(text, '\n'), 0o600)
}
