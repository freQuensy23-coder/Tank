package publish

import (
	"context"
	"errors"
	"log/slog"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type OutboxPort interface {
	Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (id int64, inserted bool, err error)
	SupersedeCards(ctx context.Context, tx store.Tx, eventID string, version int32) error
	Wake()
}

type Deps struct {
	Gen        *config.Generation
	Clock      clock.Clock
	Outbox     OutboxPort
	AlertsChat int64
	Log        *slog.Logger
}

type Cards struct {
	Deps
	labels labels
}

var _ contracts.NewsCards = (*Cards)(nil)

func New(d Deps) (*Cards, error) {
	if d.Gen == nil || d.Clock == nil || d.Outbox == nil || d.Log == nil {
		return nil, errors.New("publish: every dependency is required")
	}
	known, err := readLabels(d.Gen)
	if err != nil {
		return nil, err
	}
	return &Cards{Deps: d, labels: known}, nil
}
