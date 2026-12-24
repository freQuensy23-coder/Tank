package statements

import (
	"context"
	"runtime/debug"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func run[T any](group *errgroup.Group, target *T, read func() (T, error)) {
	group.Go(func() (err error) {
		defer func() {
			if cause := recover(); cause != nil {
				err = fault.Runtime("panic in a market statement: %v\n%s", cause, debug.Stack())
			}
		}()
		*target, err = read()
		return err
	})
}

func (r *Reader) Gather(ctx context.Context, q Request) (model.Evidence, error) {
	windows := q.Windows()
	var e model.Evidence
	first, inner := errgroup.WithContext(ctx)
	run(first, &e.Relative, func() (model.RelativeEvidence, error) {
		return r.Relative(inner, q, RelativeOptions{Outcome: true, Baselines: true})
	})
	run(first, &e.Volume, func() (model.VolumeEvidence, error) { return r.Volume(inner, q, windows) })
	run(first, &e.OI, func() (model.OIEvidence, error) { return r.OI(inner, q, OIOptions{Windows: windows, History: true}) })
	run(first, &e.Funding, func() (model.FundingEvidence, error) {
		return r.Funding(inner, q, FundingOptions{Windows: windows, State: true})
	})
	run(first, &e.Flow, func() (model.FlowEvidence, error) {
		return r.Flow(inner, q, FlowOptions{Windows: windows, Flips: windows})
	})
	run(first, &e.Supply, func() (model.SupplyEvidence, error) { return r.Supply(inner, q, windows) })
	if err := first.Wait(); err != nil {
		return model.Evidence{}, err
	}
	second, inner := errgroup.WithContext(ctx)
	run(second, &e.Liquidity, func() (model.LiquidityEvidence, error) {
		return r.Liquidity(inner, q, LiquidityOptions{Windows: windows, State: true, Volume: e.Volume, Flow: e.Flow})
	})
	run(second, &e.Series, func() (model.SeriesEvidence, error) {
		return r.Series(inner, q, SeriesOptions{Tickers: true, Health: true, LeadLag: true, Relative: e.Relative})
	})
	if err := second.Wait(); err != nil {
		return model.Evidence{}, err
	}
	return e, nil
}
