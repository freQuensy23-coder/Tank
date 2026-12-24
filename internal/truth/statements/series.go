package statements

import (
	"cmp"
	"context"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type SeriesOptions struct {
	Tickers  bool
	Health   bool
	LeadLag  bool
	Relative model.RelativeEvidence
}

func (r *Reader) Series(ctx context.Context, q Request, o SeriesOptions) (model.SeriesEvidence, error) {
	ids := idsOf(ordered(q.Snapshot.Own(nil)))
	if len(ids) == 0 {
		return model.SeriesEvidence{}, nil
	}
	common := func() values { return q.bounds().with(values{"iids": ids}) }
	var evidence model.SeriesEvidence
	group, ctx := errgroup.WithContext(ctx)
	if o.Tickers {
		run(group, &evidence.Tickers, func() ([]model.TickerVolume, error) {
			return market[model.TickerVolume](ctx, r.ch, "ticker_volumes", common().with(values{"near_s": seconds(model.NearSeries)}))
		})
	}
	if o.Health {
		run(group, &evidence.Health, func() ([]model.SeriesHealth, error) {
			return market[model.SeriesHealth](ctx, r.ch, "series_health", common().with(values{
				"look_s": seconds(q.End.Sub(q.recentStart())), "near_s": seconds(model.NearSeries),
			}))
		})
	}
	if o.LeadLag {
		if normal := q.Params.HorizonRange(o.Relative, model.W15M); normal != nil {
			run(group, &evidence.LeadLag, func() ([]model.LeadLagBars, error) {
				return market[model.LeadLagBars](ctx, r.ch, "lead_lag", common().with(values{
					"start": q.Start, "low": normal.Low, "high": normal.High,
				}))
			})
		}
	}
	if err := group.Wait(); err != nil {
		return model.SeriesEvidence{}, err
	}
	slices.SortStableFunc(evidence.Health, func(a, b model.SeriesHealth) int {
		return cmp.Or(cmp.Compare(a.Series, b.Series), cmp.Compare(a.InstrumentID, b.InstrumentID),
			cmp.Compare(a.MetricKey, b.MetricKey), cmp.Compare(a.Kind, b.Kind))
	})
	return evidence, nil
}
