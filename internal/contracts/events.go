package contracts

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Reanalysis struct {
	ItemID string
	Number int
}

type Pipeline interface {
	Reanalyse(ctx context.Context, tx store.Tx, itemID, reason string) (Reanalysis, error)
	Wake()
	Run(ctx context.Context) error
}

type Sources interface {
	Run(ctx context.Context) error
	Health(ctx context.Context) ([]FeedHealth, error)
}
