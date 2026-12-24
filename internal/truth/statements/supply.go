package statements

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func (r *Reader) Supply(ctx context.Context, q Request, windows []model.Window) (model.SupplyEvidence, error) {
	labels, starts := make([]string, len(windows)), make([]time.Time, len(windows))
	for i, w := range windows {
		labels[i], starts[i] = w.Name, q.End.Add(-w.Length)
	}
	common := func() values { return values{"token_id": q.Snapshot.TokenID, "cutoff": q.End} }
	var evidence model.SupplyEvidence
	var err error
	if evidence.Inventory, err = supply[model.SupplyInventory](ctx, r.pg, "supply_inventory", common().with(values{
		"lookback_s": float64(q.lookback()), "names": labels, "starts": starts,
	})); err != nil {
		return model.SupplyEvidence{}, err
	}
	if evidence.Pools, err = supply[model.SupplyPool](ctx, r.pg, "supply_lending", common()); err != nil {
		return model.SupplyEvidence{}, err
	}
	if evidence.Chains, err = supply[model.SupplyChain](ctx, r.pg, "supply_chains", common()); err != nil {
		return model.SupplyEvidence{}, err
	}
	return evidence, nil
}
