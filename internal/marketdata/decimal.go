package marketdata

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

const (
	scale       = 18
	squareScale = 36
	digitLimit  = 76
)

type number pydec.Dec

func (n number) MarshalJSON() ([]byte, error) { return []byte(`"` + plain(pydec.Dec(n)) + `"`), nil }

func (n *number) UnmarshalJSON(data []byte) error {
	return (*pydec.Dec)(n).UnmarshalJSON(data)
}

func plain(d pydec.Dec) string {
	switch {
	case d.IsZero():
		return "0"
	case d.Exp() > digitLimit:
		return d.String()
	}
	text := d.FormatF()
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

func round(d pydec.Dec, places int) pydec.Dec {
	if d.IsZero() {
		return pydec.Zero
	}
	if d.Exp() >= -places {
		return d
	}
	text := strings.TrimPrefix(d.String(), "-")
	text, _, _ = strings.Cut(text, "E")
	digits := strings.TrimLeft(strings.Replace(text, ".", "", 1), "0")
	drop := -d.Exp() - places
	if drop > len(digits) {
		return pydec.Zero
	}
	kept, _ := new(big.Int).SetString("0"+digits[:len(digits)-drop], 10)
	rest := digits[len(digits)-drop:]
	half := "5" + strings.Repeat("0", drop-1)
	if rest > half || rest == half && kept.Bit(0) == 1 {
		kept.Add(kept, big.NewInt(1))
	}
	if kept.Sign() == 0 {
		return pydec.Zero
	}
	sign := ""
	if d.Sign() < 0 {
		sign = "-"
	}
	return pydec.MustParse(sign + kept.String() + "E-" + strconv.Itoa(places))
}

func roundEach(places int, values ...*pydec.Dec) {
	for _, value := range values {
		*value = round(*value, places)
	}
}

func rounded(value *pydec.Dec) *pydec.Dec {
	if value == nil {
		return nil
	}
	result := round(*value, scale)
	return &result
}

func same(a, b *pydec.Dec) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
