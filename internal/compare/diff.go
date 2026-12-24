package compare

import (
	"maps"
	"math"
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

	truthLevel = 3
	tolerance  = 1e-9
)

type Difference struct {
	Level int    `json:"level"`
	Case  string `json:"case"`
	Row   string `json:"row"`
	Path  string `json:"path"`
	Kind  Kind   `json:"kind"`
	Old   any    `json:"old"`
	New   any    `json:"new"`
	Entry int    `json:"accepted_as,omitempty"`
}

type comparison struct {
	level int
	name  string
	row   string
	names *names
	found []Difference
}

func Diff(name string, old, fresh *Document) []Difference {
	c := &comparison{name: name, names: newNames()}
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
		if row, ok := after[label]; ok {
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
		if after, ok := fresh.(record.Record); ok {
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

func (c *comparison) scalar(key string, old, fresh any) bool {
	before, text := old.(string)
	after, both := fresh.(string)
	if text && both {
		if identifierKey(key) && identifier.FindString(before) == before && identifier.FindString(after) == after {
			return c.names.same(before, after)
		}
		return c.names.texts(before, after)
	}
	if record.Equal(old, fresh) && canonical(old) == canonical(fresh) {
		return true
	}
	return c.level == truthLevel && close(old, fresh)
}

func close(old, fresh any) bool {
	a, numeric := old.(float64)
	b, both := fresh.(float64)
	if !numeric || !both {
		return false
	}
	return math.Abs(a-b) <= tolerance*max(math.Abs(a), math.Abs(b))
}

func (c *comparison) array(path, key string, old, fresh []any) {
	before, after := unnamed(old), unnamed(fresh)
	if len(old) == len(fresh) && !slices.Equal(before, after) &&
		slices.Equal(slices.Sorted(slices.Values(before)), slices.Sorted(slices.Values(after))) {
		c.add(Order, path, old, fresh)
		return
	}
	pairs, left, right := aligned(before, after)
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

func unnamed(values []any) []string {
	texts := make([]string, len(values))
	for i, value := range values {
		texts[i] = blanked(canonical(value))
	}
	return texts
}

func canonical(value any) string {
	text, err := record.Canonical(value)
	if err != nil {
		return "unreadable " + strconv.Quote(err.Error())
	}
	return text
}
