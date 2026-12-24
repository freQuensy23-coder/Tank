package statements

import (
	"context"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type FlowOptions struct {
	Windows []model.Window
	Flips   []model.Window
}

func (r *Reader) Flow(ctx context.Context, q Request, o FlowOptions) (model.FlowEvidence, error) {
	spot, perps := ordered(q.Snapshot.Spot()), idsOf(ordered(q.Snapshot.Perps()))
	evidence := model.FlowEvidence{Large: q.Params.LargeBuckets()}
	group, ctx := errgroup.WithContext(ctx)
	flow := func(ids, groups, large []string) ([]model.FlowWindow, error) {
		return market[model.FlowWindow](ctx, r.ch, "flow_windows", q.bounds().with(windowed(o.Windows)).with(values{
			"instrument_ids": ids, "groups": groups, "large": large,
		}))
	}
	if len(spot) > 0 {
		run(group, &evidence.Spot, func() ([]model.FlowWindow, error) { return flow(idsOf(spot), venuesOf(spot), evidence.Large) })
	}
	if len(perps) > 0 {
		run(group, &evidence.Perp, func() ([]model.FlowWindow, error) { return flow(perps, perps, nil) })
	}
	if len(spot) > 0 && len(o.Flips) > 0 {
		run(group, &evidence.Flips, func() ([]model.FlowFlip, error) {
			return market[model.FlowFlip](ctx, r.ch, "flow_flips", q.bounds().with(windowed(o.Flips)).with(values{
				"instrument_ids": idsOf(spot), "groups": venuesOf(spot),
			}))
		})
	}
	if err := group.Wait(); err != nil {
		return model.FlowEvidence{}, err
	}
	return evidence, nil
}
