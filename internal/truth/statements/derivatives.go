package statements

import (
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type OIOptions struct {
	Windows []model.Window
	History bool
}

type FundingOptions struct {
	Windows []model.Window
	State   bool
}

func (r *Reader) OI(ctx context.Context, q Request, o OIOptions) (model.OIEvidence, error) {
	perps := ordered(q.Snapshot.Perps())
	if len(perps) == 0 {
		return model.OIEvidence{}, nil
	}
	evidence := model.OIEvidence{Instruments: idsOf(perps)}
	candidates := make([]string, len(perps))
	for i, candidate := range model.OICandidates(perps, q.Snapshot.Semantics) {
		candidates[i] = "0"
		if candidate {
			candidates[i] = "1"
		}
	}
	common := func() values {
		return q.bounds().with(windowed(o.Windows)).with(values{
			"iids": evidence.Instruments, "cand": candidates, "sync_tol_s": seconds(q.Params.OISyncTolerance),
		})
	}
	group, ctx := errgroup.WithContext(ctx)
	run(group, &evidence.Endpoints, func() ([]model.OIEndpoint, error) {
		return market[model.OIEndpoint](ctx, r.ch, "oi_endpoints", common())
	})
	if o.History {
		run(group, &evidence.History, func() ([]model.OIHistory, error) {
			return market[model.OIHistory](ctx, r.ch, "oi_history", common().with(values{
				"recent_start": q.recentStart(), "lookback_s": q.lookback(),
			}))
		})
	}
	if err := group.Wait(); err != nil {
		return model.OIEvidence{}, err
	}
	return evidence, nil
}

func (r Request) recentStart() time.Time {
	return r.Params.RecentHistoryStart(r.End, r.Snapshot.AnchorTime())
}

func (r *Reader) Funding(ctx context.Context, q Request, o FundingOptions) (model.FundingEvidence, error) {
	perps := ordered(q.Snapshot.Perps())
	if len(perps) == 0 {
		return model.FundingEvidence{}, nil
	}
	evidence := model.FundingEvidence{Instruments: idsOf(perps)}
	common := func(ids []string) values {
		return q.bounds().with(windowed(o.Windows)).with(values{"iids": ids})
	}
	first, inner := errgroup.WithContext(ctx)
	run(first, &evidence.Venues, func() ([]model.FundingVenue, error) {
		return market[model.FundingVenue](inner, r.ch, "funding", common(evidence.Instruments).with(values{"lookback_s": q.lookback()}))
	})
	if o.State {
		run(first, &evidence.Liquidations, func() ([]model.LiquidationWindow, error) {
			return market[model.LiquidationWindow](inner, r.ch, "liquidations", common(evidence.Instruments))
		})
	}
	if err := first.Wait(); err != nil {
		return model.FundingEvidence{}, err
	}
	priced := pricedInstruments(evidence.Venues)
	if !o.State || len(priced) < 2 {
		return evidence, nil
	}
	second, inner := errgroup.WithContext(ctx)
	run(second, &evidence.Dispersion, func() ([]model.FundingDispersion, error) {
		return market[model.FundingDispersion](inner, r.ch, "funding_dispersion", common(priced).with(values{"lookback_s": q.lookback()}))
	})
	run(second, &evidence.Confirmations, func() ([]model.FundingConfirmation, error) {
		return market[model.FundingConfirmation](inner, r.ch, "funding_confirmations", q.bounds().with(values{
			"iids": priced, "since": q.recentStart(),
		}))
	})
	if err := second.Wait(); err != nil {
		return model.FundingEvidence{}, err
	}
	return evidence, nil
}

func pricedInstruments(venues []model.FundingVenue) []string {
	var ids []string
	for _, venue := range venues {
		if venue.Rate8h() != nil {
			ids = append(ids, venue.InstrumentID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
