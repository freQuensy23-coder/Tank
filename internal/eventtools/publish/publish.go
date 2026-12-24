package publish

import (
	"context"
	"errors"
	"log/slog"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const publishTool = "publish_card"

type CardsPort interface {
	AlertGate(in contracts.AlertGateInput) (contracts.Gate, error)
	PreliminaryGate(event, assessment, previous record.Record, previousFailed bool) (contracts.Gate, error)
	PublicationImmediate(event, assessment, previous record.Record, decisions []record.Record) (bool, error)
	Compose(in contracts.CardInput) (string, error)
	RichMessage(text string, assessment record.Record) (record.Object, error)
}

type OutboxPort interface {
	Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (id int64, inserted bool, err error)
	SupersedeCards(ctx context.Context, tx store.Tx, eventID string, version int32) error
	Wake()
}

type OpsCardsPort interface {
	Event(ctx context.Context, tx store.Tx, eventID string) error
}

type Deps struct {
	Gen        *config.Generation
	Clock      clock.Clock
	Cards      CardsPort
	Outbox     OutboxPort
	OpsCards   OpsCardsPort
	AlertsChat int64
	Log        *slog.Logger
}

type Set struct {
	Deps
	labels labels
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	if d.Gen == nil || d.Clock == nil || d.Cards == nil || d.Outbox == nil || d.OpsCards == nil || d.Log == nil {
		return nil, errors.New("publish: every dependency is required")
	}
	known, err := readLabels(d.Gen)
	if err != nil {
		return nil, err
	}
	return &Set{Deps: d, labels: known}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{{Name: publishTool, Lock: contracts.LockEvent, Handle: s.publishCard}}
}
