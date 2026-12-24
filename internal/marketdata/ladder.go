package marketdata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

const bpsPerUnit = 10000

var askAmounts = [...]uint32{1_000, 3_000, 10_000, 30_000, 100_000, 250_000, 500_000, 1_000_000, 2_500_000, 5_000_000}

type AskStep struct {
	USD       uint32  `json:"usd"`
	ImpactBps *string `json:"impact_bps"`
}

func AskAmounts() []uint32 { return slices.Clone(askAmounts[:]) }

func EncodeAskImpact(steps []AskStep) (string, error) {
	for i, step := range steps {
		if step.USD == 0 || i > 0 && step.USD <= steps[i-1].USD {
			return "", fault.Value("Price impact amounts must increase: %d", step.USD)
		}
		if step.ImpactBps == nil {
			continue
		}
		if i > 0 && steps[i-1].ImpactBps == nil {
			return "", fault.Value("Price impact is known for %d USD but not for the smaller amount %d", step.USD, steps[i-1].USD)
		}
		if _, err := pydec.Parse(*step.ImpactBps); err != nil {
			return "", fault.Value("Price impact is not a number: %s", *step.ImpactBps)
		}
	}
	if steps == nil {
		steps = []AskStep{}
	}
	text, err := json.Marshal(steps)
	return string(text), err
}

func AskImpactAt(steps []AskStep, usd float64) (bps float64, known bool) {
	if !(usd > 0) {
		return 0, false
	}
	at := slices.IndexFunc(steps, func(step AskStep) bool { return float64(step.USD) >= usd })
	if at < 0 {
		return 0, false
	}
	upper, known := steps[at].bps()
	if !known || at == 0 || float64(steps[at].USD) == usd {
		return upper, known
	}
	lower, known := steps[at-1].bps()
	if !known {
		return 0, false
	}
	from, to := float64(steps[at-1].USD), float64(steps[at].USD)
	filledFrom, filledTo := from/(1+lower/bpsPerUnit), to/(1+upper/bpsPerUnit)
	filled := filledFrom + (filledTo-filledFrom)*(usd-from)/(to-from)
	return (usd/filled - 1) * bpsPerUnit, true
}

func (s AskStep) bps() (float64, bool) {
	if s.ImpactBps == nil {
		return 0, false
	}
	value, err := pydec.Parse(*s.ImpactBps)
	if err != nil {
		return 0, false
	}
	bps := value.Float64()
	return bps, bps > -bpsPerUnit
}

func EventHash(instrumentID string, ts time.Time, side string, price *pydec.Dec, qty pydec.Dec, nth int) string {
	paid := ""
	if price != nil {
		paid = plain(round(*price, scale))
	}
	digest := sha256.Sum256([]byte(key(instrumentID, momentText(ts), side, paid, plain(round(qty, scale)), strconv.Itoa(nth))))
	return hex.EncodeToString(digest[:])
}
