package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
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
		if row.Kind == rows.TelegramAlert {
			if err := l.redraw(ctx, tx, row); err != nil {
				return err
			}
		}
		first, _, err := telegramdb.SetSent(ctx, tx, row.ID, sent.messageID, row.WantedRev, at)
		if err == nil && !first {
			err = errSettledBefore
		}
		return err
	})
	if err != nil && !errors.Is(err, errSettledBefore) {
		return err
	}
	l.finished(ctx, row, sent.file)
	return nil
}

func (l *lane) redraw(ctx context.Context, tx store.Tx, row rows.TelegramMessage) error {
	decision, err := l.alert(ctx, tx, row)
	if err != nil || decision.ItemID == nil {
		return err
	}
	return l.OpsCards.Items(ctx, tx, *decision.ItemID)
}

func (l *lane) Fail(
	ctx context.Context, row rows.TelegramMessage, class string, final bool, retryAfter time.Duration,
) error {
	now := l.Clock.Now()
	var status rows.TelegramStatus
	err := l.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		alerted := row.Kind == rows.TelegramAlert && row.DecisionID != nil
		if alerted && (final || row.Attempts == 0 || row.Attempts >= lastAttempt) {
			if err = l.redraw(ctx, tx, row); err != nil {
				return err
			}
		}
		status, err = telegramdb.SetFailed(ctx, tx, row.ID, row.WantedRev, class, final, retryAfter, now)
		if err != nil || !alerted || status != rows.TelegramFailed {
			return err
		}
		return l.Notices.DeliveryFailed(ctx, tx, row.ID, *row.DecisionID)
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
