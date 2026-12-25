package outbox

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	pollEvery      = time.Second
	opsSpacing     = 3100 * time.Millisecond
	updateInterval = 900
)

type SenderDeps struct {
	Store       *store.Store
	Gen         *config.Generation
	Clock       clock.Clock
	IDs         clock.IDGen
	Log         *slog.Logger
	Lost        <-chan struct{}
	Outbox      *Outbox
	Client      contracts.TelegramClient
	OpsCards    contracts.OpsCards
	Notices     contracts.Notices
	TokenSheets contracts.TokenSheets
	Sessions    contracts.Sessions
}

type Sender struct {
	SenderDeps
	hold  time.Duration
	seen  digests
	lanes []*lane

	mu      sync.Mutex
	stopped chan struct{}
}

type lane struct {
	*Sender
	name telegramdb.Lane
	loop *workloop.Loop[int64, rows.TelegramMessage]

	pause sync.Mutex
	free  time.Duration
}

var _ workloop.Source[int64, rows.TelegramMessage] = (*lane)(nil)

func NewSender(d SenderDeps) (*Sender, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	s := &Sender{
		SenderDeps: d,
		hold:       time.Duration(d.Gen.ThresholdFloat("update_rate_limit_s", updateInterval) * float64(time.Second)),
	}
	for _, name := range []telegramdb.Lane{telegramdb.LaneCards, telegramdb.LaneOps, telegramdb.LaneRest} {
		s.lanes = append(s.lanes, &lane{Sender: s, name: name, loop: &workloop.Loop[int64, rows.TelegramMessage]{
			Name: "outbox." + string(name), Slots: 1, Poll: pollEvery, Clock: d.Clock, Log: d.Log, Lost: d.Lost,
		}})
	}
	d.Outbox.attach(s.Wake)
	return s, nil
}

func (s *Sender) Wake() {
	for _, l := range s.lanes {
		l.loop.Wake()
	}
}

func (s *Sender) Run(ctx context.Context) error {
	stopped := make(chan struct{})
	s.mu.Lock()
	s.stopped = stopped
	s.mu.Unlock()
	defer close(stopped)
	failures := make([]error, len(s.lanes))
	var running sync.WaitGroup
	for i, l := range s.lanes {
		if l.name == telegramdb.LaneOps {
			l.holdFor(opsSpacing)
		}
		running.Go(func() { failures[i] = l.loop.Run(ctx, l) })
	}
	running.Wait()
	return errors.Join(failures...)
}

func (s *Sender) Drain(ctx context.Context) error {
	for _, l := range s.lanes {
		l.loop.Drain()
	}
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped == nil {
		return nil
	}
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *lane) holdFor(d time.Duration) {
	l.pause.Lock()
	defer l.pause.Unlock()
	l.free = max(l.free, l.Clock.Mono()+d)
}

func (l *lane) held() bool {
	l.pause.Lock()
	defer l.pause.Unlock()
	return l.Clock.Mono() < l.free
}

func (l *lane) Due(ctx context.Context, now time.Time, _ []int64, _ int) ([]rows.TelegramMessage, error) {
	if l.held() {
		return nil, nil
	}
	row, err := telegramdb.Due(ctx, l.Store, l.name, now)
	if err != nil || row == nil {
		return nil, err
	}
	return []rows.TelegramMessage{*row}, nil
}

func (l *lane) Key(row rows.TelegramMessage) int64 { return row.ID }

func (l *lane) Later(context.Context, rows.TelegramMessage, time.Time) error { return nil }

func (l *lane) log(ctx context.Context, level slog.Level, message string, row rows.TelegramMessage, args ...any) {
	l.Log.Log(ctx, level, message, append([]any{
		redact.LoggerKey, "tank.outbox", "row", row.ID, "kind", string(row.Kind), "attempt", int(row.Attempts) + 1,
	}, args...)...)
}
