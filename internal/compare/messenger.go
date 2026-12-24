package compare

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type messenger struct {
	mu   sync.Mutex
	sent []record.Record
}

var _ contracts.TelegramClient = (*messenger)(nil)

func refused() error { return fault.Value(noTransport) }

func (m *messenger) keep(row record.Record) contracts.TelegramReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	number := int64(len(m.sent) + 1)
	row["n"] = number
	m.sent = append(m.sent, row)
	return contracts.TelegramReceipt{MessageID: number}
}

func (m *messenger) SendText(context.Context, contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return m.keep(record.Record{"method": "sendMessage"}), nil
}

func (m *messenger) SendRich(
	_ context.Context, chat int64, rich json.RawMessage, replyTo *int64,
) (contracts.TelegramReceipt, error) {
	message, err := record.Decode(rich)
	if err != nil {
		return contracts.TelegramReceipt{}, err
	}
	row := record.Record{"chat": strconv.FormatInt(chat, 10), "reply_to": nil, "rich": message}
	if replyTo != nil {
		row["reply_to"] = *replyTo
	}
	return m.keep(row), nil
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
