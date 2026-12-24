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
	Accepted    []Difference `json:"accepted"`
	Hits        []Hits       `json:"allow_list"`
	Unused      []Rule       `json:"unused_entries"`
}

type Pair struct {
	Name       string
	Old, Fresh *Document
}

func Compare(pairs []Pair, allow *AllowList) *Report {
	r := &Report{Rows: map[int]int{}}
	for _, pair := range pairs {
		for _, l := range lists() {
			r.Rows[l.level] += len(pair.Old.Rows(l.name))
		}
		unexplained, accepted := allow.Apply(Diff(pair.Name, pair.Old, pair.Fresh))
		r.Unexplained, r.Accepted = append(r.Unexplained, unexplained...), append(r.Accepted, accepted...)
	}
	r.Hits, r.Unused = allow.Hits(), allow.Unused()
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
	for level := 1; level <= 8; level++ {
		fmt.Fprintf(b, "level %d: %d rows, %d unexplained, %d accepted\n", level, r.Rows[level],
			countLevel(r.Unexplained, level), countLevel(r.Accepted, level))
	}
	b.WriteString("\nUnexplained differences\n")
	for _, g := range grouped(r.Unexplained) {
		d := g.first
		fmt.Fprintf(b, "%d %s %s x%d [%s: %s]\n    old %s\n    new %s\n", d.Level, d.Kind, d.Path, g.count, d.Case, d.Row,
			shortened(d.Old), shortened(d.New))
	}
	b.WriteString("\nAccepted differences\n")
	for _, hit := range r.Hits {
		if hit.Path != "" && hit.Count > 0 {
			fmt.Fprintf(b, "%d x%d %s: %s\n", hit.Number, hit.Count, hit.Path, hit.Reason)
		}
	}
	b.WriteString("\nEntries of the allow-list without a hit\n")
	for _, one := range r.Unused {
		fmt.Fprintf(b, "%d %s: %s\n", one.Number, one.Path, one.Reason)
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
