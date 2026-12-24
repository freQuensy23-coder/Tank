package supply

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	etherscanHost     = "api.etherscan.io"
	pacingWindow      = 3600.0
	dayWindow         = 86400.0
	budgetExhausted   = "ETHERSCAN_BUDGET_EXHAUSTED"
	dailyLimitReached = "ETHERSCAN_DAILY_LIMIT_REACHED"
)

type deferredError struct {
	reason string
	retry  time.Duration
}

func (e *deferredError) Error() string     { return e.reason }
func (e *deferredError) ErrorKind() string { return "EtherscanBudgetDeferred" }

type etherscanBudget struct {
	clock        clock.Clock
	budgets      *ratebudget.Budgets
	configured   any
	perDay       float64
	prepaid      int
	refused      *deferredError
	blockedUntil time.Time
}

func newEtherscanBudget(gen *config.Generation, c clock.Clock, budgets *ratebudget.Budgets) (*etherscanBudget, error) {
	b := &etherscanBudget{clock: c, budgets: budgets}
	if !gen.Has("api_limits.yaml") {
		return b, nil
	}
	document, err := gen.YAML("api_limits")
	if err != nil {
		return nil, err
	}
	for _, rule := range records(document, "limits") {
		if record.Str(rule, "provider") == "etherscan" {
			b.configured = rule["tank_max_requests_per_day"]
			b.perDay, _ = record.Float(rule, "tank_max_requests_per_day")
			break
		}
	}
	return b, nil
}

func (b *etherscanBudget) limit() string { return record.PyStr(b.configured) }

func (b *etherscanBudget) openPass() { b.refused = nil }

func (b *etherscanBudget) blocked() error {
	if left := b.blockedUntil.Sub(b.clock.Now()); left > 0 {
		return &deferredError{dailyLimitReached, left}
	}
	return nil
}

func (b *etherscanBudget) providerLimitReached() error {
	now := b.clock.Now().UTC()
	b.blockedUntil = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	return b.blocked()
}

func (b *etherscanBudget) charge(ctx context.Context, calls int) error {
	if err := b.blocked(); err != nil {
		return err
	}
	if b.configured == nil {
		return nil
	}
	if b.refused != nil {
		return b.refused
	}
	for _, bucket := range []ratebudget.Bucket{
		{Key: etherscanHost, Capacity: b.perDay * pacingWindow / dayWindow, Window: pacingWindow},
		{Key: etherscanHost, Capacity: b.perDay, Window: dayWindow},
	} {
		if float64(calls) > bucket.Capacity {
			return semantic("ETHERSCAN_REFRESH_EXCEEDS_HOURLY_BUDGET")
		}
		wait, err := b.budgets.TryAcquire(ctx, bucket, ratebudget.Options{Weight: float64(calls), Host: etherscanHost})
		if err != nil {
			return err
		}
		if wait > 0 {
			b.refused = &deferredError{budgetExhausted, wait}
			return b.refused
		}
	}
	return nil
}

func (b *etherscanBudget) reserve(ctx context.Context, calls int) error {
	b.prepaid = 0
	if calls > 0 {
		if err := b.charge(ctx, calls); err != nil {
			return err
		}
	}
	b.prepaid = calls
	return nil
}

func (b *etherscanBudget) admit(ctx context.Context) error { return b.charge(ctx, 1) }

func (b *etherscanBudget) spend(ctx context.Context, reserved bool) error {
	if !reserved || b.prepaid <= 0 {
		return b.admit(ctx)
	}
	if err := b.blocked(); err != nil {
		return err
	}
	b.prepaid--
	return nil
}

func semantic(format string, args ...any) error {
	return fault.Wrap("SemanticError", nil, format, args...)
}
