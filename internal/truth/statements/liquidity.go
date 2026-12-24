package statements

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const fragmentationLength = 15 * time.Minute

type LiquidityOptions struct {
	Windows []model.Window
	State   bool
	Volume  model.VolumeEvidence
	Flow    model.FlowEvidence
}

func (r *Reader) Liquidity(ctx context.Context, q Request, o LiquidityOptions) (model.LiquidityEvidence, error) {
	spot := ordered(q.Snapshot.Spot())
	if len(spot) == 0 {
		return model.LiquidityEvidence{}, nil
	}
	common := func() values {
		return q.bounds().with(values{"instrument_ids": idsOf(spot), "groups": venuesOf(spot)})
	}
	books, err := q.books(o.Windows)
	if err != nil {
		return model.LiquidityEvidence{}, err
	}
	var evidence model.LiquidityEvidence
	var ladders []model.AskLadder
	group, ctx := errgroup.WithContext(ctx)
	run(group, &evidence.Books, func() ([]model.BookLiquidity, error) {
		return market[model.BookLiquidity](ctx, r.ch, "book_liquidity", common().with(windowed(o.Windows)).with(books))
	})
	if o.State {
		run(group, &ladders, func() ([]model.AskLadder, error) {
			return market[model.AskLadder](ctx, r.ch, "book_tiers", common())
		})
		run(group, &evidence.Pairs, func() ([]model.BookPair, error) {
			quotes := make([]string, len(spot))
			for i, instrument := range spot {
				quotes[i] = instrument.QuoteAsset
			}
			return market[model.BookPair](ctx, r.ch, "book_fragmentation", common().with(values{
				"quotes": quotes, "length_us": fragmentationLength.Microseconds(), "interval_us": q.Params.BookInterval.Microseconds(),
				"conversion_bps": num.Float(q.Params.ConversionUncertaintyBps),
			}))
		})
	}
	if err := group.Wait(); err != nil {
		return model.LiquidityEvidence{}, err
	}
	if !o.State {
		return evidence, nil
	}
	if evidence.TierUSD, err = model.TierNotionals(q.Params, o.Volume, o.Flow, o.Windows, q.End); err != nil {
		return model.LiquidityEvidence{}, err
	}
	evidence.Tiers, err = bookTiers(ladders, evidence.TierUSD)
	return evidence, err
}

func (r Request) books(windows []model.Window) (values, error) {
	band := num.Float(r.Params.DepthBandPct)
	key, known := map[float64]string{0.5: "p0_5", 1: "p1", 2: "p2"}[band]
	if !known {
		return nil, fault.Value("Invalid threshold for the market calculation: %s", "depth_band_pct")
	}
	since, anchored := r.End.Add(-time.Hour), ""
	for _, w := range windows {
		since = earlier(since, r.End.Add(-w.Length))
	}
	if anchor := r.Snapshot.AnchorTime(); anchor != nil {
		since = earlier(since, anchor.Add(-time.Hour))
		anchored = strconv.FormatInt(anchor.UnixMicro(), 10)
	}
	return values{
		"since": since, "anchor_us": anchored, "band_key": key, "band_pct": band,
		"interval_us": r.Params.BookInterval.Microseconds(), "refill_us": r.Params.RefillWindow.Microseconds(),
		"resilience_us": r.Params.ResilienceWindow.Microseconds(),
	}, nil
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func bookTiers(ladders []model.AskLadder, tiers []model.Tiers) ([]model.BookTier, error) {
	total := 0.0
	steps := make([][]marketdata.AskStep, len(ladders))
	for i, ladder := range ladders {
		if ladder.AskP1 != nil {
			total += *ladder.AskP1
		}
		if ladder.AskImpact == nil {
			continue
		}
		if err := json.Unmarshal([]byte(*ladder.AskImpact), &steps[i]); err != nil {
			return nil, fault.Wrap(fault.ValueError, err, "Invalid ask_impact of a book of %s", ladder.Venue)
		}
	}
	var rows []model.BookTier
	for _, tier := range tiers {
		for i, ladder := range ladders {
			row := model.BookTier{Window: tier.Window, Venue: ladder.Venue, ObservedAt: ladder.ObservedAt, AskP1: ladder.AskP1}
			for n, usd := range tier.USD {
				if usd == nil {
					continue
				}
				row.Slippage[n] = impact(steps[i], *usd)
				if ladder.AskP1 != nil && total != 0 {
					row.Split[n] = impact(steps[i], *usd**ladder.AskP1/total)
				}
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func impact(steps []marketdata.AskStep, usd float64) *float64 {
	if bps, known := marketdata.AskImpactAt(steps, usd); known {
		return &bps
	}
	return nil
}
