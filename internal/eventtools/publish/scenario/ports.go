package scenario

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

var (
	_ compute.MarketPort   = (*Market)(nil)
	_ compute.TruthPort    = (*Truth)(nil)
	_ compute.OpsCardsPort = (*OpsCards)(nil)
	_ publish.OutboxPort   = (*Outbox)(nil)
)

type Market struct {
	Captured []string
	Anchors  []contracts.Anchor
	Err      error
}

func (m *Market) Escalate(
	_ context.Context, _ string, tokens []contracts.TokenPriority, anchor contracts.Anchor, _ time.Time,
) error {
	for _, token := range tokens {
		m.Captured = append(m.Captured, token.TokenID)
	}
	m.Anchors = append(m.Anchors, anchor)
	return m.Err
}

type Truth struct {
	Fresh   map[string]record.Record
	Before  func()
	Err     error
	Cutoffs []time.Time
	world   *World
}

func (t *Truth) Compute(_ context.Context, _, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	t.Cutoffs = append(t.Cutoffs, cutoff)
	if t.Before != nil {
		t.Before()
	}
	if t.Err != nil {
		return nil, t.Err
	}
	analysis := t.world.AddTruth(tokenID, cutoff, t.Fresh[tokenID])
	return &analysis, nil
}

type Outbox struct {
	Woken int
	Err   error
	clock clock.Clock
}

func (o *Outbox) Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (int64, bool, error) {
	if o.Err != nil {
		return 0, false, o.Err
	}
	return telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: m.Kind, DedupKey: m.Key, ChatID: m.ChatID, EventID: &m.EventID,
		CardVersion: &m.CardVersion, SessionID: &m.SessionID, NextAttemptAt: m.NotBefore, CreatedAt: o.clock.Now(),
		ReplyTo: m.ReplyTo,
	})
}

func (o *Outbox) SupersedeCards(ctx context.Context, tx store.Tx, eventID string, version int32) error {
	_, err := telegramdb.Supersede(ctx, tx, eventID, version)
	return err
}

func (o *Outbox) Wake() { o.Woken++ }

type OpsCards struct {
	Events []string
	Err    error
}

func (o *OpsCards) Event(_ context.Context, _ store.Tx, eventID string) error {
	o.Events = append(o.Events, eventID)
	return o.Err
}

type folder string

func (f folder) Folder(string) string { return string(f) }

type Logs struct {
	mu    sync.Mutex
	Lines []map[string]any
}

func (l *Logs) Enabled(context.Context, slog.Level) bool { return true }

func (l *Logs) WithAttrs([]slog.Attr) slog.Handler { return l }

func (l *Logs) WithGroup(string) slog.Handler { return l }

func (l *Logs) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := map[string]any{"message": r.Message}
	r.Attrs(func(a slog.Attr) bool {
		line[a.Key] = a.Value.Any()
		return true
	})
	l.Lines = append(l.Lines, line)
	return nil
}
