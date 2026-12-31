package read

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Moves struct {
	set    *Set
	prices PricePort
}

func NewMoves(set *Set, prices PricePort) *Moves { return &Moves{set: set, prices: prices} }

func (m *Moves) Since(ctx context.Context, token string, since, now time.Time) (percent float64, known bool, err error) {
	end := now.Truncate(time.Minute).Add(-priceDelay)
	instruments := m.set.registry.spotIDs(token)
	if len(instruments) == 0 || !end.After(since) {
		return 0, false, nil
	}
	limited, cancel := context.WithTimeout(ctx, priceTimeout)
	defer cancel()
	found, err := m.prices.Benchmark(limited, instruments, since, end, now)
	if err != nil {
		return 0, false, err
	}
	move, known := record.Float(found, "r_raw")
	return move * 100, known, nil
}
