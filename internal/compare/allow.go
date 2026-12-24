package compare

import (
	_ "embed"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	acceptedDifferences = 49
	anyDepth            = "**"
)

//go:embed allow.json
var allowed []byte

type Rule struct {
	Number int    `json:"n"`
	Path   string `json:"path"`
	Kind   Kind   `json:"kind"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Reason string `json:"reason"`
	Unseen string `json:"unseen"`
}

type rule struct {
	Rule
	segments   []string
	old, fresh *regexp.Regexp
	hits       int
}

type AllowList struct {
	rules []*rule
}

func Accepted() (*AllowList, error) { return ParseAllowList(allowed) }

func ParseAllowList(raw []byte) (*AllowList, error) {
	var given []Rule
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&given); err != nil {
		return nil, fault.Value("The allow-list cannot be read: %s", err.Error())
	}
	list := &AllowList{}
	for _, one := range given {
		if one.Number < 1 || one.Number > acceptedDifferences {
			return nil, fault.Value("The allow-list names the accepted difference %d, which does not exist", one.Number)
		}
		if one.Reason == "" || (one.Path == "") == (one.Unseen == "") {
			return nil, fault.Value("The accepted difference %d needs a reason and either a path or unseen", one.Number)
		}
		made := &rule{Rule: one, segments: strings.Split(one.Path, ".")}
		for _, part := range []struct {
			text   string
			target **regexp.Regexp
		}{{one.Old, &made.old}, {one.New, &made.fresh}} {
			if part.text == "" {
				continue
			}
			compiled, err := regexp.Compile("(?s)" + part.text)
			if err != nil {
				return nil, fault.Value("The accepted difference %d has a wrong pattern: %s", one.Number, err.Error())
			}
			*part.target = compiled
		}
		list.rules = append(list.rules, made)
	}
	return list, nil
}

func (r *rule) accepts(d Difference) bool {
	if r.Path == "" || r.Kind != "" && r.Kind != d.Kind {
		return false
	}
	return covers(r.segments, strings.Split(d.Path, ".")) &&
		(r.old == nil || r.old.MatchString(canonical(d.Old))) && (r.fresh == nil || r.fresh.MatchString(canonical(d.New)))
}

func covers(pattern, segments []string) bool {
	if len(pattern) == 0 {
		return len(segments) == 0
	}
	if pattern[0] == anyDepth {
		return covers(pattern[1:], segments) || len(segments) > 0 && covers(pattern, segments[1:])
	}
	if len(segments) == 0 {
		return false
	}
	fits, err := path.Match(strings.NewReplacer("[", `\[`, "]", `\]`).Replace(pattern[0]), segments[0])
	return err == nil && fits && covers(pattern[1:], segments[1:])
}

func (l *AllowList) Apply(found []Difference) (unexplained, accepted []Difference) {
	for _, d := range found {
		i := slices.IndexFunc(l.rules, func(r *rule) bool { return r.accepts(d) })
		if i < 0 {
			unexplained = append(unexplained, d)
			continue
		}
		l.rules[i].hits++
		d.Entry = l.rules[i].Number
		accepted = append(accepted, d)
	}
	return unexplained, accepted
}

type Hits struct {
	Rule
	Count int `json:"count"`
}

func (l *AllowList) Hits() []Hits {
	counted := make([]Hits, len(l.rules))
	for i, r := range l.rules {
		counted[i] = Hits{Rule: r.Rule, Count: r.hits}
	}
	return counted
}

func (l *AllowList) Unused() []Rule {
	var unused []Rule
	for _, r := range l.rules {
		if r.Path != "" && r.hits == 0 {
			unused = append(unused, r.Rule)
		}
	}
	return unused
}
