package outbox

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

type Deps struct {
	Store *store.Store
	Clock clock.Clock
}

type Outbox struct {
	Deps

	mu      sync.Mutex
	wake    func()
	settled chan struct{}
}

var _ contracts.Outbox = (*Outbox)(nil)

func New(d Deps) (*Outbox, error) {
	return &Outbox{Deps: d, settled: make(chan struct{})}, nil
}

func (o *Outbox) Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (id int64, inserted bool, err error) {
	var content json.RawMessage
	if m.Content != nil {
		if content, err = json.Marshal(m.Content); err != nil {
			return 0, false, err
		}
	}
	id, inserted, err = telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: m.Kind, DedupKey: m.Key, ChatID: m.ChatID, ReplyTo: m.ReplyTo,
		EventID: optional(m.EventID), ItemID: optional(m.ItemID), SessionID: optional(m.SessionID),
		CardVersion: optional(m.CardVersion), SheetID: optional(m.SheetID), Content: content,
		NextAttemptAt: m.NotBefore, CreatedAt: o.Clock.Now(),
	})
	if err == nil && inserted {
		tx.AfterCommit(func(context.Context) { o.Wake() })
	}
	return id, inserted, err
}

func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

func (o *Outbox) SupersedeCards(ctx context.Context, tx store.Tx, eventID string, version int32) error {
	_, err := telegramdb.Supersede(ctx, tx, eventID, version)
	return err
}

func (o *Outbox) Await(ctx context.Context, id int64) (contracts.SendState, error) {
	state := contracts.SendState{Status: rows.TelegramPending}
	for {
		settled := o.nextSettled()
		row, err := telegramdb.Get(ctx, o.Store, id)
		if ctx.Err() != nil {
			return state, ctx.Err()
		}
		if err != nil {
			return contracts.SendState{}, err
		}
		if row == nil {
			return contracts.SendState{}, fault.Value("Delivery subject does not exist")
		}
		state = contracts.SendState{Status: row.Status}
		if row.MessageID != nil {
			state.MessageID = *row.MessageID
		}
		if row.Error != nil {
			state.Error = *row.Error
		}
		if row.Status != rows.TelegramPending {
			return state, nil
		}
		select {
		case <-settled:
		case <-ctx.Done():
			return state, ctx.Err()
		}
	}
}

func (o *Outbox) Wake() {
	o.mu.Lock()
	wake := o.wake
	o.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (o *Outbox) attach(wake func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.wake = wake
}

func (o *Outbox) nextSettled() <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.settled
}

func (o *Outbox) announce() {
	o.mu.Lock()
	defer o.mu.Unlock()
	close(o.settled)
	o.settled = make(chan struct{})
}
