package compare

import (
	_ "embed"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	acceptedDifferences = 49
	anyDepth            = "**"
)

type Verdict string

const (
	GoDefect     Verdict = "GO_DEFECT"
	PythonDefect Verdict = "PYTHON_DEFECT"
	Proposed     Verdict = "PROPOSED"
)

//go:embed allow.json
var allowed []byte

//go:embed findings.json
var classified []byte

type Rule struct {
	Number  int     `json:"n,omitempty"`
	ID      string  `json:"id,omitempty"`
	Verdict Verdict `json:"verdict,omitempty"`

	Path   string `json:"path,omitempty"`
	Kind   Kind   `json:"kind,omitempty"`
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
	Reason string `json:"reason"`
	Unseen string `json:"unseen,omitempty"`
}

type rule struct {
	Rule
	segments   []string
	old, fresh *regexp.Regexp
	hits       int
}

func (r Rule) label() string {
	if r.ID != "" {
		return r.ID
	}
	return strconv.Itoa(r.Number)
}

type AllowList struct {
	rules []*rule
}

func Accepted() (*AllowList, error) { return ParseAllowList(allowed) }

func Findings() (*AllowList, error) { return ParseFindings(classified) }

func ParseAllowList(raw []byte) (*AllowList, error) {
	return parseRules(raw, func(one Rule) error {
		if one.Number < 1 || one.Number > acceptedDifferences {
			return fault.Value("The allow-list names the accepted difference %d, which does not exist", one.Number)
		}
		if one.ID != "" || one.Verdict != "" {
			return fault.Value("The accepted difference %d has no id and no verdict of its own", one.Number)
		}
		if (one.Path == "") == (one.Unseen == "") {
			return fault.Value("The accepted difference %d needs either a path or unseen", one.Number)
		}
		return nil
	})
}

func ParseFindings(raw []byte) (*AllowList, error) {
	return parseRules(raw, func(one Rule) error {
		if one.ID == "" || one.Number != 0 {
			return fault.Value("A finding has an id and no number")
		}
		if one.Verdict != GoDefect && one.Verdict != PythonDefect && one.Verdict != Proposed {
			return fault.Value("The finding %s has the unknown verdict %s", one.ID, string(one.Verdict))
		}
		if (one.Path == "") == (one.Unseen == "") {
			return fault.Value("The finding %s needs either a path or unseen", one.ID)
		}
		return nil
	})
}

func parseRules(raw []byte, check func(Rule) error) (*AllowList, error) {
	var given []Rule
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&given); err != nil {
		return nil, fault.Value("The list of differences cannot be read: %s", err.Error())
	}
	list := &AllowList{}
	for _, one := range given {
		if err := check(one); err != nil {
			return nil, err
		}
		if one.Reason == "" {
			return nil, fault.Value("The difference %s needs a reason", one.label())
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
				return nil, fault.Value("The difference %s has a wrong pattern: %s", one.label(), err.Error())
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
		d.Entry = l.rules[i].label()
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
