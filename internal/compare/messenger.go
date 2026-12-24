package compare

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type messenger struct{ sent atomic.Int64 }

var _ contracts.TelegramClient = (*messenger)(nil)

func refused() error { return fault.Value(noTransport) }

func (m *messenger) next() contracts.TelegramReceipt {
	return contracts.TelegramReceipt{MessageID: m.sent.Add(1)}
}

func (m *messenger) SendText(context.Context, contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return m.next(), nil
}

func (m *messenger) SendRich(
	context.Context, int64, json.RawMessage, *int64,
) (contracts.TelegramReceipt, error) {
	return m.next(), nil
}

func (m *messenger) SendDocument(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return contracts.TelegramReceipt{}, refused()
}

func (m *messenger) SendPhoto(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return contracts.TelegramReceipt{}, refused()
}

func (m *messenger) EditText(context.Context, int64, int64, string) error { return refused() }

func (m *messenger) Chat(context.Context, string) (int64, error) { return 0, refused() }

func (m *messenger) GetUpdates(context.Context, int64, time.Duration) ([]contracts.RawUpdate, error) {
	return nil, refused()
}

func (m *messenger) GetMe(context.Context) (int64, error) { return 0, refused() }

func (m *messenger) Member(context.Context, int64, int64) (string, error) { return "", refused() }

func (m *messenger) AnswerCallback(context.Context, string, string, bool) error { return refused() }

func (m *messenger) ClearButtons(context.Context, int64, int64) error { return refused() }

func (m *messenger) Typing(context.Context, int64) error { return refused() }

func (m *messenger) Download(context.Context, string, int64) ([]byte, error) { return nil, refused() }
