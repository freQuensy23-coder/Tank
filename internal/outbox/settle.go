package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	sendLimit    = 150 * time.Second
	settleLimit  = 10 * time.Second
	lastAttempt  = 4
	mostRefusals = 3

	expired = "EXPIRED"
)

var (
	settlePauses = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

	errSettledBefore = errors.New("this delivery was recorded before")
)

type effects struct {
	Decisions map[string]struct {
		Action            string     `json:"action"`
		EntryPrice        *pydec.Dec `json:"entry_price"`
		InvalidationPrice *pydec.Dec `json:"invalidation_price"`
		TrackingEnded     bool       `json:"tracking_ended"`
		Actionable        *bool      `json:"actionable"`
	} `json:"decisions"`
	Milestones []string `json:"milestone_watch_ids"`
}

func effectsOf(card rows.Card) (found effects, err error) {
	raw, err := json.Marshal(card.Evidence)
	if err != nil {
		return found, err
	}
	return found, json.Unmarshal(raw, &found)
}

type failure struct {
	class string
	after time.Duration
}

func (f *failure) Error() string             { return "Telegram delivery failed" }
func (f *failure) ErrorKind() string         { return f.class }
func (f *failure) RetryAfter() time.Duration { return f.after }

func (l *lane) Do(ctx context.Context, row rows.TelegramMessage) workloop.Outcome {
	if tooOld(row, l.Clock.Now()) {
		return workloop.GiveUp(expired)
	}
	sending, cancel := context.WithTimeout(ctx, sendLimit)
	sent, err := l.deliver(sending, row)
	cancel()
	if err != nil {
		class, final, after := l.verdict(row, err)
		if ctx.Err() == nil {
			l.log(ctx, slog.LevelWarn, "Telegram delivery failed", row, "class", class, "at", fault.Site(err))
		}
		if final {
			return workloop.GiveUp(class)
		}
		return workloop.Retry(&failure{class: class, after: after})
	}
	at := l.Clock.Now()
	if refused := l.settle(ctx, row, func(ctx context.Context) error { return l.record(ctx, row, sent, at) }); refused != nil {
		return workloop.GiveUp(fault.KindOf(refused))
	}
	return workloop.Done()
}

func (l *lane) verdict(row rows.TelegramMessage, err error) (class string, final bool, after time.Duration) {
	refused := refusal(err)
	if refused == nil {
		return fault.KindOf(err), false, 0
	}
	class = "HTTP " + strconv.Itoa(refused.HTTPStatus)
	if row.Kind == rows.TelegramItem {
		switch refused.HTTPStatus {
		case http.StatusBadRequest, http.StatusForbidden:
			return class, true, 0
		case http.StatusTooManyRequests:
			l.holdFor(max(refused.After, time.Second<<row.Attempts))
		}
	}
	return class, false, refused.After
}

func (l *lane) settle(ctx context.Context, row rows.TelegramMessage, write func(ctx context.Context) error) error {
	base, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var helper sync.WaitGroup
	defer helper.Wait()
	defer cancel()
	helper.Go(func() {
		select {
		case <-ctx.Done():
		case <-base.Done():
			return
		}
		grace, stop := context.WithTimeout(base, settleLimit)
		defer stop()
		<-grace.Done()
		cancel()
	})
	refusals := 0
	for try := 0; ; try++ {
		err := guarded(base, write)
		if err == nil {
			l.log(ctx, slog.LevelInfo, "Telegram message sent", row)
			return nil
		}
		l.log(ctx, slog.LevelError, "A sent Telegram message could not be recorded", row, "class", fault.KindOf(err))
		if store.Refused(err) {
			refusals++
		}
		if refusals == mostRefusals {
			return err
		}
		if l.Clock.Sleep(base, settlePauses[min(try, len(settlePauses)-1)]) != nil {
			return nil
		}
	}
}

func guarded(ctx context.Context, write func(ctx context.Context) error) (err error) {
	defer func() {
		if recover() != nil {
			err = fault.Wrap(fault.Panic, nil, "panic while recording a delivery")
		}
	}()
	attempt, cancel := context.WithTimeout(ctx, settleLimit)
	defer cancel()
	return write(attempt)
}

func (l *lane) record(ctx context.Context, row rows.TelegramMessage, sent delivered, at time.Time) error {
	err := l.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if sent.card != nil {
			return l.recordCard(ctx, tx, row, sent, at)
		}
		_, _, err := telegramdb.SetSent(ctx, tx, row.ID, sent.messageID, row.WantedRev, at)
		return err
	})
	if err != nil && !errors.Is(err, errSettledBefore) {
		return err
	}
	l.finished(ctx, row, sent.file)
	return nil
}

func (l *lane) recordCard(
	ctx context.Context, tx store.Tx, row rows.TelegramMessage, sent delivered, at time.Time,
) error {
	event := sent.card.EventID
	locked, err := eventsdb.Lock(ctx, tx, event)
	if err != nil {
		return err
	}
	current, err := telegramdb.Get(ctx, tx, row.ID)
	if err != nil {
		return err
	}
	if current == nil || current.MessageID != nil {
		return errSettledBefore
	}
	earlier, err := telegramdb.FirstCard(ctx, tx, event)
	if err != nil {
		return err
	}
	if earlier == nil {
		if err := l.askResearch(ctx, tx, locked[event], *sent.card, at); err != nil {
			return err
		}
	}
	if err := l.OpsCards.Event(ctx, tx, event); err != nil {
		return err
	}
	if sent.card.Kind != rows.CardPreliminary {
		if err := l.apply(ctx, tx, *sent.card, sent.effects, at); err != nil {
			return err
		}
	}
	first, _, err := telegramdb.SetSent(ctx, tx, row.ID, sent.messageID, row.WantedRev, at)
	if err != nil {
		return err
	}
	if !first {
		return errSettledBefore
	}
	return telegramdb.Hold(ctx, tx, event, at.Add(l.hold))
}

func (l *lane) apply(ctx context.Context, tx store.Tx, card rows.Card, found effects, at time.Time) error {
	if err := eventsdb.ConsumeWatches(ctx, tx, found.Milestones, at); err != nil {
		return err
	}
	for _, token := range slices.Sorted(maps.Keys(found.Decisions)) {
		decision := found.Decisions[token]
		if decision.TrackingEnded || decision.Actionable != nil && !*decision.Actionable {
			continue
		}
		var err error
		switch decision.Action {
		case "START":
			_, err = eventsdb.OpenCall(ctx, tx, rows.Call{
				CallID: l.IDs.NewID("call"), EventID: card.EventID, TokenID: token, CardVersion: card.Version, OpenedAt: at,
				EntryPrice: decision.EntryPrice, InvalidationPrice: decision.InvalidationPrice,
			})
		case "EXIT":
			_, err = eventsdb.CloseCall(ctx, tx, card.EventID, token, "EXIT", at)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *lane) Fail(
	ctx context.Context, row rows.TelegramMessage, class string, final bool, retryAfter time.Duration,
) error {
	now := l.Clock.Now()
	var status rows.TelegramStatus
	err := l.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		card := row.Kind == rows.TelegramCard && row.EventID != nil && row.CardVersion != nil
		if card {
			if _, err = eventsdb.Lock(ctx, tx, *row.EventID); err != nil {
				return err
			}
			if final || row.Attempts == 0 || row.Attempts >= lastAttempt {
				if err = l.OpsCards.Event(ctx, tx, *row.EventID); err != nil {
					return err
				}
			}
		}
		status, err = telegramdb.SetFailed(ctx, tx, row.ID, row.WantedRev, class, final, retryAfter, now)
		if err != nil || !card || status != rows.TelegramFailed {
			return err
		}
		return l.Notices.DeliveryFailed(ctx, tx, row.ID, *row.EventID, *row.CardVersion)
	})
	if err != nil {
		return err
	}
	if status != rows.TelegramPending {
		l.finished(ctx, row, pathOf(row))
	}
	return nil
}

func pathOf(row rows.TelegramMessage) string {
	var content rows.FileContent
	if row.Kind != rows.TelegramFile || json.Unmarshal(row.Content, &content) != nil {
		return ""
	}
	return content.Path
}

func (l *lane) finished(ctx context.Context, row rows.TelegramMessage, file string) {
	if file != "" {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			l.log(ctx, slog.LevelWarn, "A sent file could not be removed", row, "class", string(fault.OSError))
		}
	}
	l.Outbox.announce()
}
