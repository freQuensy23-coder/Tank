package golden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
)

type CompareOptions struct {
	Ignore     []string
	FloatULP   int
	IntEqFloat bool
}

const shownDifferences = 20

func Diff(want json.RawMessage, got any, o CompareOptions) string {
	expected, err := Decode(want)
	if err != nil {
		return "unreadable expected value: " + err.Error()
	}
	actual, err := plain(got)
	if err != nil {
		return err.Error()
	}
	c := comparison{options: o}
	c.compare("$", expected, actual)
	if len(c.differences) > shownDifferences {
		more := len(c.differences) - shownDifferences
		c.differences = append(c.differences[:shownDifferences], fmt.Sprintf("and %d more", more))
	}
	return strings.Join(c.differences, "\n")
}

type comparison struct {
	options     CompareOptions
	differences []string
}

func (c *comparison) report(path string, want, got any) {
	c.note(path, "want "+show(want)+", got "+show(got))
}

func (c *comparison) note(path, text string) {
	c.differences = append(c.differences, path+": "+text)
}

func (c *comparison) ignored(path, key string) bool {
	return slices.ContainsFunc(c.options.Ignore, func(entry string) bool {
		return entry == key || entry == strings.TrimPrefix(path, "$.")
	})
}

func (c *comparison) compare(path string, want, got any) {
	switch w := want.(type) {
	case map[string]any:
		if g, ok := got.(map[string]any); ok {
			c.objects(path, w, g)
			return
		}
	case []any:
		if g, ok := got.([]any); ok {
			c.lists(path, w, g)
			return
		}
	case []byte:
		if g, ok := got.([]byte); ok && bytes.Equal(w, g) {
			return
		}
	case time.Time:
		if g, ok := got.(time.Time); ok && w.Equal(g) {
			return
		}
	default:
		if c.scalars(want, got) {
			return
		}
	}
	c.report(path, want, got)
}

func (c *comparison) objects(path string, want, got map[string]any) {
	keys := slices.Collect(maps.Keys(want))
	for key := range got {
		if _, ok := want[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		child := path + "." + key
		if c.ignored(child, key) {
			continue
		}
		w, wanted := want[key]
		g, present := got[key]
		switch {
		case !present:
			c.note(child, "missing, want "+show(w))
		case !wanted:
			c.note(child, "unexpected "+show(g))
		default:
			c.compare(child, w, g)
		}
	}
}

func (c *comparison) lists(path string, want, got []any) {
	if len(want) != len(got) {
		c.note(path, fmt.Sprintf("want %d items, got %d", len(want), len(got)))
	}
	for i := range min(len(want), len(got)) {
		c.compare(fmt.Sprintf("%s[%d]", path, i), want[i], got[i])
	}
}

func (c *comparison) scalars(want, got any) bool {
	wantFloat, wantIsFloat := want.(float64)
	gotFloat, gotIsFloat := got.(float64)
	if wantIsFloat && gotIsFloat {
		return c.floats(wantFloat, gotFloat)
	}
	wantInt, wantIsInt := want.(json.Number)
	gotInt, gotIsInt := got.(json.Number)
	switch {
	case wantIsInt && gotIsInt:
		return wantInt == gotInt
	case wantIsInt && gotIsFloat:
		return c.options.IntEqFloat && sameNumber(wantInt, gotFloat)
	case wantIsFloat && gotIsInt:
		return c.options.IntEqFloat && sameNumber(gotInt, wantFloat)
	}
	return want == got
}

func sameNumber(whole json.Number, f float64) bool {
	n, ok := new(big.Rat).SetString(string(whole))
	return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && n.Cmp(new(big.Rat).SetFloat64(f)) == 0
}

func (c *comparison) floats(want, got float64) bool {
	if math.IsNaN(want) || math.IsNaN(got) {
		return math.IsNaN(want) && math.IsNaN(got)
	}
	if want == got {
		return math.Signbit(want) == math.Signbit(got) || c.options.FloatULP > 0
	}
	if math.IsInf(want, 0) || math.IsInf(got, 0) {
		return false
	}
	distance := new(big.Int).Sub(ordinal(want), ordinal(got))
	return distance.CmpAbs(big.NewInt(int64(c.options.FloatULP))) <= 0
}

func ordinal(f float64) *big.Int {
	position := new(big.Int).SetUint64(math.Float64bits(math.Abs(f)))
	if math.Signbit(f) {
		position.Neg(position)
	}
	return position
}
