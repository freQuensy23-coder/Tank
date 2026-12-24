package model

import (
	"math"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Dec = pydec.Dec

func Ptr[T any](v T) *T { return &v }

func FromFloat(f float64) Dec { return pydec.MustParse(record.FloatRepr(f)) }

func FromColumn(f float64) Dec {
	return pydec.MustParse(strings.TrimSuffix(record.FloatRepr(f), ".0"))
}

func DecOf(f *float64) *Dec {
	if f == nil {
		return nil
	}
	return Ptr(FromFloat(*f))
}

func FloatOf(d *Dec) *float64 {
	if d == nil {
		return nil
	}
	return Ptr(num.Float(*d))
}

func Zero() Dec { return pydec.FromInt(0) }

func Ratio(a, b *Dec) *float64 {
	if a == nil || b == nil || b.IsZero() {
		return nil
	}
	quotient, err := num.Div(*a, *b)
	if err != nil {
		return nil
	}
	return Ptr(num.Float(quotient))
}

func RatioFloat(a, b *float64) *float64 { return Ratio(DecOf(a), DecOf(b)) }

func StrictMajority(part, total *Dec) *bool {
	if part == nil || total == nil || total.Sign() <= 0 {
		return nil
	}
	return Ptr(num.Add(*part, *part).Cmp(*total) > 0)
}

type Range struct{ Low, High float64 }

func (r Range) List() []float64 { return []float64{r.Low, r.High} }

func Beyond(v *float64, r *Range) *bool {
	if v == nil || r == nil {
		return nil
	}
	return Ptr(*v < r.Low || *v > r.High)
}

func Within(v *float64, r *Range) *bool { return Not(Beyond(v, r)) }

type DecRange struct{ Low, High Dec }

func (r DecRange) List() []Dec { return []Dec{r.Low, r.High} }

func NewDecRange(low, high *float64) *DecRange {
	if low == nil || high == nil {
		return nil
	}
	return &DecRange{Low: FromFloat(*low), High: FromFloat(*high)}
}

func BeyondDec(v *Dec, r *DecRange) *bool {
	if v == nil || r == nil {
		return nil
	}
	return Ptr(v.Cmp(r.Low) < 0 || v.Cmp(r.High) > 0)
}

func WithinDec(v *Dec, r *DecRange) *bool { return Not(BeyondDec(v, r)) }

func Not(b *bool) *bool {
	if b == nil {
		return nil
	}
	return Ptr(!*b)
}

func IsTrue(b *bool) bool  { return b != nil && *b }
func IsFalse(b *bool) bool { return b != nil && !*b }

func percentileAt(length int, p float64) (at, next int, rest float64) {
	k := float64(length-1) * p
	at = int(k)
	return at, min(at+1, length-1), k - float64(at)
}

func Percentile(values []float64, p float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Sorted(slices.Values(values))
	at, next, rest := percentileAt(len(sorted), p)
	step := float64(sorted[next]-sorted[at]) * rest
	return Ptr(sorted[at] + float64(step))
}

func PercentileDec(values []Dec, p float64) *Dec {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.SortedStableFunc(slices.Values(values), pydec.Cmp)
	at, next, rest := percentileAt(len(sorted), p)
	step := num.Mul(num.Sub(sorted[next], sorted[at]), FromFloat(rest))
	return Ptr(num.Add(sorted[at], step))
}

func (p Params) Normal(values []float64) *Range {
	low, high := Percentile(values, p.NormalQuantiles[0]), Percentile(values, p.NormalQuantiles[1])
	if low == nil || high == nil {
		return nil
	}
	return &Range{Low: *low, High: *high}
}

type Decomposition struct {
	Position, Markup, Interaction Dec
	PositionShare                 *float64
}

func Decompose(n0, n1, p0, p1 Dec) Decomposition {
	added, moved := num.Sub(n1, n0), num.Sub(p1, p0)
	d := Decomposition{Position: num.Mul(added, p0), Markup: num.Mul(n0, moved), Interaction: num.Mul(added, moved)}
	size := num.Add(num.Add(Abs(d.Position), Abs(d.Markup)), Abs(d.Interaction))
	d.PositionShare = Ratio(Ptr(Abs(d.Position)), &size)
	return d
}

func Abs(d Dec) Dec {
	if d.Sign() < 0 {
		return num.Sub(Zero(), d)
	}
	return d
}

func SumFloats(values []float64) float64 {
	sum, lost := 0.0, 0.0
	for _, value := range values {
		next := sum + value
		if math.Abs(sum) >= math.Abs(value) {
			lost += (sum - next) + value
		} else {
			lost += (value - next) + sum
		}
		sum = next
	}
	if lost != 0 && !math.IsInf(lost, 0) && !math.IsNaN(lost) {
		return sum + lost
	}
	return sum
}
