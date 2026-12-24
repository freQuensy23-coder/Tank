package statements

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type RelativeOptions struct {
	Outcome   bool
	Baselines bool
}

func (r *Reader) Benchmark(ctx context.Context, instruments []string, start, end, knownBy time.Time) (model.BenchmarkReaction, error) {
	rows, err := market[model.BenchmarkReaction](ctx, r.ch, "benchmark_reaction", values{
		"instrument_ids": instruments, "window_start": start, "window_end": end, "assembled": knownBy,
	})
	if err != nil {
		return model.BenchmarkReaction{}, err
	}
	if len(rows) != 1 {
		return model.BenchmarkReaction{}, fault.Value("benchmark_reaction returned %d rows, not 1", len(rows))
	}
	return rows[0], nil
}

func (r *Reader) Relative(ctx context.Context, q Request, o RelativeOptions) (model.RelativeEvidence, error) {
	registry := model.NewRegistry(q.Snapshot)
	evidence := model.RelativeEvidence{BTC: registry.BTC, ETH: registry.ETH}
	ids := registry.Candidates
	if registry.BTC != "" && !slices.Contains(ids, registry.BTC) {
		ids = append(slices.Clone(ids), registry.BTC)
	}
	group, inner := errgroup.WithContext(ctx)
	run(group, &evidence.References, func() ([]model.ReferencePrice, error) {
		return market[model.ReferencePrice](inner, r.ch, "reference_prices", q.bounds().with(values{
			"instrument_ids": ids, "start": q.Start, "lookback_s": q.lookback(),
		}))
	})
	if peers := registry.PeerInstruments(); o.Baselines && len(peers) > 0 {
		run(group, &evidence.Peers, func() ([]model.SectorReturn, error) {
			return market[model.SectorReturn](inner, r.ch, "sector_returns", q.peers(peers))
		})
	}
	if err := group.Wait(); err != nil {
		return model.RelativeEvidence{}, err
	}
	evidence.Reference = model.ReferenceChoice(evidence.References, registry.Candidates)
	if !o.Baselines {
		return evidence, nil
	}
	given, err := q.baselines(registry, evidence, o.Outcome)
	if err != nil {
		return model.RelativeEvidence{}, err
	}
	evidence.Horizons, err = market[model.RelativeHorizon](ctx, r.ch, "relative_baselines", given)
	return evidence, err
}

func (r Request) peers(ids []string) values {
	windows := model.FixedWindows()
	slices.SortStableFunc(windows, func(a, b model.Window) int { return cmp.Compare(a.Length, b.Length) })
	windows = append(windows, model.Window{Name: model.Event, Length: r.End.Sub(r.Start)})
	labels, starts, ends := make([]string, len(windows)), make([]string, len(windows)), make([]string, len(windows))
	for i, w := range windows {
		labels[i], starts[i], ends[i] = w.Name, clickhouse.Time(r.End.Add(-w.Length)), clickhouse.Time(r.End)
	}
	return r.bounds().with(values{"lookback_s": r.lookback(), "peer_ids": ids, "names": labels, "starts": starts, "ends": ends})
}

func (r Request) baselines(registry model.Registry, evidence model.RelativeEvidence, outcome bool) (values, error) {
	raw := math.NaN()
	if reference, found := evidence.ReferenceOf(evidence.Reference); found {
		moved, err := model.EventRawReturn(&reference)
		if err != nil {
			return nil, err
		}
		if moved != nil {
			raw = *moved
		}
	}
	plan := model.HorizonPlan(r.Start, r.End, outcome)
	windows, ends := make([]model.Window, len(plan)), make([]string, len(plan))
	for i, h := range plan {
		windows[i], ends[i] = h.Window, clickhouse.Time(h.End)
	}
	isBTC := 0
	if registry.Benchmark {
		isBTC = 1
	}
	return r.bounds().with(windowed(windows)).with(values{
		"lookback_s": r.lookback(), "ref": evidence.Reference, "btc": registry.BTC, "eth": registry.ETH, "is_btc": isBTC,
		"start": r.Start, "blume": r.Params.BetaBlumeWeight, "min_pairs": r.Params.MinPairs(), "event_raw": raw, "ends": ends,
	}), nil
}

func (r *Reader) Volume(ctx context.Context, q Request, windows []model.Window) (model.VolumeEvidence, error) {
	ids := idsOf(q.Snapshot.Own(nil))
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return model.VolumeEvidence{}, nil
	}
	evidence := model.VolumeEvidence{Instruments: ids}
	group, ctx := errgroup.WithContext(ctx)
	run(group, &evidence.Windows, func() ([]model.WindowVolume, error) {
		return market[model.WindowVolume](ctx, r.ch, "window_volumes", q.bounds().with(windowed(windows)).with(values{"instrument_ids": ids}))
	})
	run(group, &evidence.Normals, func() ([]model.VolumeNormal, error) {
		return market[model.VolumeNormal](ctx, r.ch, "volume_normal", q.bounds().with(windowed(windows)).with(values{
			"instrument_ids": ids, "lookback_s": q.lookback(), "min_days": q.Params.HistoryMinDays,
		}))
	})
	run(group, &evidence.Buckets, func() ([]model.VolumeBucket, error) {
		spot := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !strings.Contains(id, ":spot:") })
		return market[model.VolumeBucket](ctx, r.ch, "volume_buckets", q.bounds().with(values{"instrument_ids": spot}))
	})
	if err := group.Wait(); err != nil {
		return model.VolumeEvidence{}, err
	}
	return evidence, nil
}
