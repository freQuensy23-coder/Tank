package replay

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	sendLimit = 30 * time.Second

	noReceipt   = "insufficient_fixture: one captured SENT delivery receipt required"
	noLineage   = "Replay delivery has no unique original publication lineage"
	notSent     = "Fresh delivery code rejected or deferred the recorded SENT transition"
	notDelivery = "FIRST_REFERENCE_NO_CAPTURED_DELIVERY"

	cardMessagesSQL = `SELECT id FROM tank.telegram_messages WHERE direction = 'OUT' AND kind = 'CARD' ORDER BY id`
)

func (r *run) deliver(ctx context.Context, limit time.Time) error {
	if r.c.fixture != nil {
		return nil
	}
	cards, err := store.Collect[int64](ctx, r.world.Store, cardMessagesSQL, nil)
	if err != nil {
		return err
	}
	for i, id := range cards {
		row, err := telegramdb.Get(ctx, r.world.Store, id)
		if err != nil {
			return err
		}
		if row == nil || row.Status != rows.TelegramPending {
			continue
		}
		if len(r.c.receipts) == 0 {
			return refuse(noReceipt)
		}
		sent, err := r.c.receipt(i + 1)
		if err != nil {
			return err
		}
		if sent.at.After(limit) {
			continue
		}
		if err := r.send(ctx, *row, sent); err != nil {
			return err
		}
	}
	return nil
}

func (c *Case) receipt(card int) (*receipt, error) {
	var found []receipt
	for _, known := range c.receipts {
		if known.card == card {
			found = append(found, known)
		}
	}
	switch len(found) {
	case 0:
		return nil, diverge(noLineage)
	case 1:
		return &found[0], nil
	}
	return nil, refuse(noReceipt)
}

func (r *run) send(ctx context.Context, row rows.TelegramMessage, sent *receipt) error {
	if sent.at.After(r.world.Clock.Now()) {
		if err := r.loader.advance(ctx, sent.at); err != nil {
			return err
		}
	}
	if row.NextAttemptAt.After(r.world.Clock.Now()) {
		return diverge(notSent)
	}
	r.telegram.arm(sent)
	defer r.telegram.arm(nil)
	sending, stop := context.WithCancel(ctx)
	done := r.background(sending, r.services.Sender.Run)
	defer func() {
		stop()
		<-done
	}()
	r.services.Sender.Wake()
	started := r.world.Clock.Mono()
	for r.world.Clock.Mono()-started < sendLimit {
		if err := r.abort.cause(); err != nil {
			return err
		}
		now, err := telegramdb.Get(ctx, r.world.Store, row.ID)
		if err != nil {
			return err
		}
		switch {
		case now.Status == rows.TelegramSent:
			return nil
		case now.Status != rows.TelegramPending || now.Attempts > row.Attempts:
			return diverge(notSent)
		}
		if err := r.world.Clock.Sleep(ctx, pollEvery); err != nil {
			return err
		}
	}
	return diverge(notSent)
}

func (r *run) background(ctx context.Context, work func(ctx context.Context) error) (done <-chan struct{}) {
	ended := make(chan struct{})
	r.working.Go(func() {
		defer close(ended)
		err := guarded(ctx, work)
		if ctx.Err() == nil {
			if err == nil {
				err = refuse("A replay service stopped before the replay was over")
			}
			_ = r.abort.set(err)
		}
	})
	return ended
}

func guarded(ctx context.Context, work func(ctx context.Context) error) (err error) {
	defer panicked(&err)
	return work(ctx)
}

func (c *Case) gaps(missing []any) []any {
	gaps := slices.Clone(missing)
	if c.trades > 0 {
		gaps = append(gaps, record.Record{"kind": "MARKET_TRADES", "rows": c.trades})
	}
	if c.fixture != nil {
		gaps = append(gaps, record.Record{"kind": "DELIVERY", "reason": notDelivery})
	}
	return gaps
}
