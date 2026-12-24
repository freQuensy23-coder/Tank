package compare

import (
	"cmp"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Kind string

const (
	Missing Kind = "MISSING"
	Extra   Kind = "EXTRA"
	Changed Kind = "CHANGED"
	Order   Kind = "ORDER"

	truthLevel  = 3
	tolerance   = 1e-9
	alignDigits = 8
	alikeShare  = 0.5
)

var (
	decimal  = regexp.MustCompile(`^-?\d+(\.\d+)?([eE][-+]?\d+)?$`)
	fraction = regexp.MustCompile(`-?\d+\.\d+([eE][-+]?\d+)?`)
)

type Difference struct {
	Level int    `json:"level"`
	Case  string `json:"case"`
	Row   string `json:"row"`
	Path  string `json:"path"`
	Kind  Kind   `json:"kind"`
	Old   any    `json:"old"`
	New   any    `json:"new"`
	Entry string `json:"entry,omitempty"`
}

type comparison struct {
	level int
	name  string
	row   string
	names *names
	fed   *names
	found []Difference
}

func Diff(name string, old, fresh *Document) []Difference {
	c := &comparison{name: name, names: newNames(), fed: newNames()}
	for _, l := range lists() {
		c.level = l.level
		c.list(l, old.Rows(l.name), fresh.Rows(l.name))
	}
	return c.found
}

func (c *comparison) add(kind Kind, path string, old, fresh any) {
	c.found = append(c.found, Difference{
		Level: c.level, Case: c.name, Row: c.row, Path: path, Kind: kind, Old: old, New: fresh,
	})
}

func labelled(l list, rows []record.Record) (labels []string, byLabel map[string]record.Record) {
	sorted := slices.Clone(rows)
	slices.SortStableFunc(sorted, func(a, b record.Record) int {
		return strings.Compare(blanked(canonical(a)), blanked(canonical(b)))
	})
	seen, byLabel := map[string]int{}, map[string]record.Record{}
	for _, row := range sorted {
		byLabel[l.label(row, seen)] = row
	}
	return slices.Sorted(maps.Keys(byLabel)), byLabel
}

func (c *comparison) list(l list, old, fresh []record.Record) {
	labels, before := labelled(l, old)
	added, after := labelled(l, fresh)
	for _, label := range labels {
		c.row = label
		path := l.name
		if l.name == ToolResults {
			path += "." + record.Str(before[label], "tool")
		}
		if row, ok := after[label]; ok && before[label]["feed"] == feedPython {
			own := c.names
			c.names = c.fed
			c.object(path, before[label], row)
			c.names = own
		} else if ok {
			c.object(path, before[label], row)
		} else {
			c.add(Missing, path, before[label], nil)
		}
	}
	for _, label := range added {
		if _, ok := before[label]; !ok {
			c.row = label
			c.add(Extra, l.name, nil, after[label])
		}
	}
}

func (c *comparison) object(path string, old, fresh record.Record) {
	keys := slices.Sorted(maps.Keys(old))
	for _, key := range keys {
		inner := path + "." + key
		if value, ok := fresh[key]; ok {
			c.value(inner, key, old[key], value)
		} else {
			c.add(Missing, inner, old[key], nil)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(fresh)) {
		if _, ok := old[key]; !ok {
			c.add(Extra, path+"."+key, nil, fresh[key])
		}
	}
}

func (c *comparison) value(path, key string, old, fresh any) {
	switch before := old.(type) {
	case record.Record:
		if after, ok := fresh.(record.Record); ok && refusal(before) == refusal(after) && due(key, before) == due(key, after) {
			c.object(path, before, after)
			return
		}
	case []any:
		if after, ok := fresh.([]any); ok {
			c.array(path+"[]", key, before, after)
			return
		}
	}
	if !c.scalar(key, old, fresh) {
		c.add(Changed, path, old, fresh)
	}
}

func refusal(answer record.Record) string {
	_, explained := answer["error"].(string)
	switch {
	case answer["ok"] == false:
		return "ok"
	case explained && answer["accepted"] == false:
		return "accepted"
	}
	return ""
}

func due(key string, milestone record.Record) string {
	if key != "next_milestone" {
		return ""
	}
	return record.PyStr(milestone["due_at"])
}

func (c *comparison) scalar(key string, old, fresh any) bool {
	before, text := old.(string)
	after, both := fresh.(string)
	if text && both {
		if identifierKey(key) && identifier.FindString(before) == before && identifier.FindString(after) == after {
			return c.names.same(before, after)
		}
		return c.names.texts(before, after) || c.level == truthLevel && close(old, fresh)
	}
	if record.Equal(old, fresh) && canonical(old) == canonical(fresh) {
		return true
	}
	return c.level == truthLevel && close(old, fresh)
}

func close(old, fresh any) bool {
	_, text := old.(string)
	_, both := fresh.(string)
	a, numeric := number(old)
	b, comparable := number(fresh)
	if text != both || !numeric || !comparable {
		return false
	}
	return math.Abs(a-b) <= tolerance*max(math.Abs(a), math.Abs(b))
}

func number(value any) (float64, bool) {
	text, ok := value.(string)
	if !ok {
		text = canonical(value)
	}
	if !decimal.MatchString(text) {
		return 0, false
	}
	n, err := strconv.ParseFloat(text, 64)
	return n, err == nil
}

func (c *comparison) array(path, key string, old, fresh []any) {
	before, after := c.unnamed(old), c.unnamed(fresh)
	if len(old) == len(fresh) && !slices.Equal(before, after) &&
		slices.Equal(slices.Sorted(slices.Values(before)), slices.Sorted(slices.Values(after))) {
		c.add(Order, path, old, fresh)
		return
	}
	pairs, left, right := aligned(before, after)
	alike, left, right := paired(old, fresh, left, right)
	pairs = append(pairs, alike...)
	for _, pair := range pairs {
		c.value(path, key, old[pair[0]], fresh[pair[1]])
	}
	for _, i := range left {
		c.add(Missing, path, old[i], nil)
	}
	for _, i := range right {
		c.add(Extra, path, nil, fresh[i])
	}
}

func aligned(old, fresh []string) (pairs [][2]int, left, right []int) {
	if len(old) == len(fresh) {
		for i := range old {
			pairs = append(pairs, [2]int{i, i})
		}
		return pairs, nil, nil
	}
	used := make([]bool, len(fresh))
	var open []int
	for i, value := range old {
		at := -1
		for j, other := range fresh {
			if !used[j] && other == value {
				at = j
				break
			}
		}
		if at < 0 {
			open = append(open, i)
			continue
		}
		used[at] = true
		pairs = append(pairs, [2]int{i, at})
	}
	for j := range fresh {
		if !used[j] {
			right = append(right, j)
		}
	}
	return pairs, open, right
}

func paired(old, fresh []any, left, right []int) (pairs [][2]int, before, after []int) {
	type match struct {
		pair  [2]int
		share float64
	}
	var matches []match
	for _, i := range left {
		for _, j := range right {
			if share := likeness(old[i], fresh[j]); share >= alikeShare {
				matches = append(matches, match{[2]int{i, j}, share})
			}
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.share, a.share) })
	before, after = slices.Clone(left), slices.Clone(right)
	for _, m := range matches {
		i, j := slices.Index(before, m.pair[0]), slices.Index(after, m.pair[1])
		if i < 0 || j < 0 {
			continue
		}
		pairs = append(pairs, m.pair)
		before, after = slices.Delete(before, i, i+1), slices.Delete(after, j, j+1)
	}
	return pairs, before, after
}

func likeness(old, fresh any) float64 {
	before, isRow := old.(record.Record)
	after, both := fresh.(record.Record)
	if !isRow || !both {
		return 0
	}
	one, other := map[string]string{}, map[string]string{}
	leaves("", before, one)
	leaves("", after, other)
	same := 0
	for path, value := range one {
		if text, ok := other[path]; ok && text == value {
			same++
		}
	}
	return float64(same) / float64(max(1, min(len(one), len(other))))
}

func leaves(path string, value any, found map[string]string) {
	switch v := value.(type) {
	case record.Record:
		for key, inner := range v {
			leaves(path+"."+key, inner, found)
		}
	case []any:
		for i, inner := range v {
			leaves(path+"."+strconv.Itoa(i), inner, found)
		}
	default:
		found[path] = fraction.ReplaceAllStringFunc(blanked(canonical(v)), rounded)
	}
}

func (c *comparison) unnamed(values []any) []string {
	texts := make([]string, len(values))
	for i, value := range values {
		texts[i] = blanked(canonical(value))
		if c.level == truthLevel {
			texts[i] = fraction.ReplaceAllStringFunc(texts[i], rounded)
		}
	}
	return texts
}

func rounded(text string) string {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return strconv.FormatFloat(n, 'g', alignDigits, 64)
}

func canonical(value any) string {
	text, err := record.Canonical(value)
	if err != nil {
		return "unreadable " + strconv.Quote(err.Error())
	}
	return text
}
