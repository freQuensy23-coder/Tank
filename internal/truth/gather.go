package truth

import (
	"context"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/statements"
)

func read[T any](ctx context.Context, group *errgroup.Group, wanted bool, target *T, run func(context.Context) (T, error)) {
	if !wanted {
		return
	}
	group.Go(func() error {
		return fault.Guard(func() (err error) {
			*target, err = run(ctx)
			return err
		})
	})
}

func (s *Service) gather(ctx context.Context, q statements.Request, n condition.Needs) (model.Evidence, error) {
	var e model.Evidence
	first, inner := errgroup.WithContext(ctx)
	read(inner, first, n.Relative, &e.Relative, func(ctx context.Context) (model.RelativeEvidence, error) {
		return s.reader.Relative(ctx, q, statements.RelativeOptions{Baselines: n.Baselines})
	})
	read(inner, first, len(n.Volume) > 0, &e.Volume, func(ctx context.Context) (model.VolumeEvidence, error) {
		return s.reader.Volume(ctx, q, n.Volume)
	})
	read(inner, first, len(n.OI) > 0, &e.OI, func(ctx context.Context) (model.OIEvidence, error) {
		return s.reader.OI(ctx, q, statements.OIOptions{Windows: n.OI, History: n.OIHistory})
	})
	read(inner, first, len(n.Funding) > 0, &e.Funding, func(ctx context.Context) (model.FundingEvidence, error) {
		return s.reader.Funding(ctx, q, statements.FundingOptions{Windows: n.Funding, State: n.FundingState})
	})
	read(inner, first, len(n.Flow) > 0, &e.Flow, func(ctx context.Context) (model.FlowEvidence, error) {
		return s.reader.Flow(ctx, q, statements.FlowOptions{Windows: n.Flow, Flips: n.Flips})
	})
	read(inner, first, len(n.Supply) > 0, &e.Supply, func(ctx context.Context) (model.SupplyEvidence, error) {
		return s.reader.Supply(ctx, q, n.Supply)
	})
	if err := first.Wait(); err != nil {
		return model.Evidence{}, err
	}
	second, inner := errgroup.WithContext(ctx)
	read(inner, second, len(n.Liquidity) > 0, &e.Liquidity, func(ctx context.Context) (model.LiquidityEvidence, error) {
		return s.reader.Liquidity(ctx, q, statements.LiquidityOptions{Windows: n.Liquidity, State: n.LiquidityState, Volume: e.Volume, Flow: e.Flow})
	})
	read(inner, second, n.Tickers || n.Health || n.LeadLag, &e.Series, func(ctx context.Context) (model.SeriesEvidence, error) {
		return s.reader.Series(ctx, q, statements.SeriesOptions{Tickers: n.Tickers, Health: n.Health, LeadLag: n.LeadLag, Relative: e.Relative})
	})
	if err := second.Wait(); err != nil {
		return model.Evidence{}, err
	}
	return e, nil
}
