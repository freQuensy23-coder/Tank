package read

import (
	"cmp"
	"context"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const seriesKeep = 7

type stored struct {
	newest    []rows.SupplyObs
	available []rows.SupplyObs
}

func (s *Set) readVolume(ctx context.Context, _ contracts.ToolCall, args record.Record) (any, error) {
	token, cutoff := record.Str(args, "token_id"), s.clock.Now()
	spots := s.registry.spots(token)
	found, err := s.tickers(ctx, spots, cutoff)
	if err != nil {
		return nil, err
	}
	return coveredVolume(token, spots, found, cutoff), nil
}

func (s *Set) getTokenFacts(
	ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, prepared any,
) (any, error) {
	volume, ok := prepared.(volumeAt)
	if !ok {
		return nil, fault.Runtime("get_token_facts was not prepared")
	}
	token := record.Str(args, "token_id")
	var found stored
	var err error
	if found.newest, err = capturedb.NewestSupply(ctx, tx, token, volume.cutoff); err != nil {
		return nil, err
	}
	if found.available, err = capturedb.NewestAvailableSupply(ctx, tx, token, volume.cutoff); err != nil {
		return nil, err
	}
	return s.registry.facts(token, found, volume)
}

func (r registry) facts(token string, found stored, volume volumeAt) (record.Record, error) {
	schedule := newestSchedule(found.available)
	unlocks, err := schedule.around(volume.cutoff)
	if err != nil {
		return nil, err
	}
	summary, err := schedule.summary(volume.cutoff)
	if err != nil {
		return nil, err
	}
	return record.Record{
		"registry": r.view(record.Record{"token_id": token}), "analysis_cutoff": timeprec.ISO(volume.cutoff),
		"supply_obs": supplyViews(found.newest), "covered_daily_volume": volume.view,
		"unlock_summary": summary, "unlocks": unlocks,
	}, nil
}

func supplyViews(newest []rows.SupplyObs) []any {
	newest = slices.Clone(newest)
	slices.SortStableFunc(newest, func(a, b rows.SupplyObs) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Chain, b.Chain))
	})
	views := []any{}
	for _, obs := range newest {
		view := record.CloneRecord(obs.Payload)
		if view == nil {
			view = record.Record{}
		}
		view["token_id"], view["kind"], view["ts"] = obs.TokenID, string(obs.Kind), timeprec.ISO(obs.TS)
		view["available"] = obs.Reason == nil
		if obs.Reason != nil {
			view["reason"] = *obs.Reason
		}
		if obs.Chain != "" {
			view["chain"] = obs.Chain
		}
		views = append(views, compactSeries(view))
	}
	return views
}

func newestSchedule(available []rows.SupplyObs) schedule {
	for _, obs := range available {
		if obs.Kind != rows.SupplyUnlocks {
			continue
		}
		list := records(obs.Payload, "unlocks")
		slices.SortStableFunc(list, byDateAndLabel)
		var found schedule
		for i, row := range list {
			if i+1 < len(list) && byDateAndLabel(row, list[i+1]) == 0 {
				continue
			}
			view := record.CloneRecord(row)
			view["token_id"], view["observed_at"] = obs.TokenID, timeprec.ISO(obs.TS)
			found = append(found, view)
		}
		return found
	}
	return nil
}

func byDateAndLabel(a, b record.Record) int {
	return cmp.Or(cmp.Compare(record.Str(a, "date"), record.Str(b, "date")), cmp.Compare(labelOf(a), labelOf(b)))
}

func compactSeries(value any) any {
	switch x := value.(type) {
	case record.Record:
		out := make(record.Record, len(x))
		for key, item := range x {
			out[key] = compactSeries(item)
		}
		return out
	case []any:
		kept := x
		if len(x) > 2*seriesKeep {
			kept = x[len(x)-seriesKeep:]
		}
		out := make([]any, len(kept))
		for i, item := range kept {
			out[i] = compactSeries(item)
		}
		if len(kept) < len(x) {
			return record.Record{"count": len(x), "last": out}
		}
		return out
	}
	return value
}
