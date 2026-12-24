package replay

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Mode string

const (
	CapturedTools Mode = "CAPTURED_TOOLS"
	FreshSession  Mode = "FRESH_AGENT_SESSION"
)

func ParseMode(name string) (Mode, error) {
	switch name {
	case "captured-tools":
		return CapturedTools, nil
	case "fresh-session":
		return FreshSession, nil
	}
	return "", refuse("Unknown replay mode")
}

type World struct {
	Mode        Mode
	Gen         *config.Generation
	Store       *store.Store
	ClickHouse  *clickhouse.Client
	Clock       *Clock
	IDs         clock.IDGen
	Log         *slog.Logger
	Classifier  contracts.Classifier
	Searcher    contracts.Searcher
	PageFetcher contracts.PageFetcher
	Tools       func(contracts.ToolSet) contracts.ToolSet
	Telegram    contracts.TelegramClient
	Capture     contracts.Capture
	OpsCards    contracts.OpsCards
	Notices     contracts.Notices
}

type TimerPort interface {
	Tick(ctx context.Context, now time.Time) error
	Close()
}

type SenderPort interface {
	Run(ctx context.Context) error
	Wake()
}

type RunnerPort interface {
	Run(ctx context.Context) error
	Wake()
}

type SessionsPort interface {
	RunnerPort
	Folder(sessionID string) string
}

type Services struct {
	Dispatcher   contracts.ToolDispatcher
	TokenSheets  contracts.TokenSheets
	SourcePolicy contracts.SourcePolicy
	SourceParser contracts.SourceParser
	Sessions     SessionsPort
	Pipeline     RunnerPort
	Timer        TimerPort
	Sender       SenderPort
	Close        func(ctx context.Context, sessionIDs []string) error
}

type Build func(ctx context.Context, w *World) (*Services, error)

func (s *Services) check(mode Mode) error {
	if s == nil || s.Dispatcher == nil || s.TokenSheets == nil || s.SourcePolicy == nil || s.SourceParser == nil ||
		s.Sessions == nil {
		return refuse("A replay needs a dispatcher, token sheets, a source policy, a source parser and sessions")
	}
	if mode == FreshSession && (s.Pipeline == nil || s.Timer == nil || s.Sender == nil) {
		return refuse("A fresh session needs the pipeline, the timer and the sender")
	}
	return nil
}

type abort struct {
	mu   sync.Mutex
	err  error
	stop context.CancelFunc
}

func (a *abort) set(err error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err == nil {
		a.err = err
	}
	a.stop()
	return err
}

func (a *abort) cause() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

type noCapture struct{}

func (noCapture) Fetch(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return captureapi.FetchResponse{}, refuse("Network forbidden during replay: tank-capture fetch")
}

func (noCapture) Repair(
	context.Context, string, time.Time, time.Time, time.Duration,
) (map[string]captureapi.Repaired, error) {
	return nil, refuse("Network forbidden during replay: tank-capture repair")
}

func (noCapture) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, false }

type noOps struct{}

func (noOps) Items(context.Context, store.Tx, ...string) error { return nil }

func (noOps) Session(context.Context, store.Tx, string) error           { return nil }
func (noOps) Merged(context.Context, store.Tx, string, ...string) error { return nil }

func (noOps) Event(context.Context, store.Tx, string) error { return nil }

func (noOps) Render(context.Context, store.Querier, string, time.Time) (string, error) {
	return "", refuse("Ops cards are not rendered during replay")
}

func (noOps) EntryErrors(context.Context, store.Tx, string, string, []contracts.EntryError, time.Time) error {
	return nil
}

func (noOps) DeliveryFailed(context.Context, store.Tx, int64, string, int32) error { return nil }

func (noOps) InputFailed(context.Context, store.Tx, string, contracts.InputKind, string) error {
	return nil
}

type telegram struct {
	chat  int64
	abort *abort

	mu    sync.Mutex
	armed *receipt
}

func (t *telegram) arm(r *receipt) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.armed = r
}

func (t *telegram) send(chat int64) (contracts.TelegramReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if chat != t.chat {
		return contracts.TelegramReceipt{}, refuse(noTransport)
	}
	if t.armed == nil {
		return contracts.TelegramReceipt{}, t.abort.set(refuse(noTransport))
	}
	id := t.armed.messageID
	t.armed = nil
	return contracts.TelegramReceipt{MessageID: id}, nil
}

func (t *telegram) SendText(_ context.Context, m contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return t.send(m.ChatID)
}

func (t *telegram) SendRich(
	_ context.Context, chat int64, _ json.RawMessage, _ *int64,
) (contracts.TelegramReceipt, error) {
	return t.send(chat)
}

func (t *telegram) SendDocument(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return contracts.TelegramReceipt{}, refuse(noTransport)
}

func (t *telegram) SendPhoto(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return contracts.TelegramReceipt{}, refuse(noTransport)
}

func (t *telegram) EditText(context.Context, int64, int64, string) error { return refuse(noTransport) }

func (t *telegram) Chat(context.Context, string) (int64, error) { return 0, refuse(noTransport) }

func (t *telegram) GetUpdates(context.Context, int64, time.Duration) ([]contracts.RawUpdate, error) {
	return nil, refuse(noTransport)
}

func (t *telegram) GetMe(context.Context) (int64, error) { return 0, refuse(noTransport) }

func (t *telegram) Member(context.Context, int64, int64) (string, error) {
	return "", refuse(noTransport)
}

func (t *telegram) AnswerCallback(context.Context, string, string, bool) error {
	return refuse(noTransport)
}

func (t *telegram) ClearButtons(context.Context, int64, int64) error { return refuse(noTransport) }

func (t *telegram) Typing(context.Context, int64) error { return refuse(noTransport) }

func (t *telegram) Download(context.Context, string, int64) ([]byte, error) {
	return nil, refuse(noTransport)
}
