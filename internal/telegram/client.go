package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/mymmrac/telego"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

const (
	sendWait = 8 * time.Second
	readWait = 35 * time.Second

	fileTooLarge fault.Kind = "FileTooLarge"
)

var (
	ErrFileRefused  = fault.Wrap(fileTooLarge, nil, "Telegram refused the file download")
	ErrFileTooLarge = fault.Wrap(fileTooLarge, nil, "Telegram file exceeds 20 MB")
)

type Deps struct {
	Gen       *config.Generation
	Transport http.RoundTripper
}

type Client struct {
	sending, reading *caller
	me               atomic.Int64
}

var _ contracts.TelegramClient = (*Client)(nil)

var errNotConfigured = fault.Value("Telegram token and destination must be configured")

func New(d Deps) (*Client, error) {
	token := string(d.Gen.Settings().TelegramToken)
	if token == "" {
		return nil, errNotConfigured
	}
	sending, err := newCaller(token, sendWait, d.Transport)
	if err != nil {
		return nil, err
	}
	reading, err := newCaller(token, readWait, d.Transport)
	if err != nil {
		return nil, err
	}
	return &Client{sending: sending, reading: reading}, nil
}

func (c *Client) Chat(ctx context.Context, name string) (int64, error) {
	if name == "" {
		return 0, errNotConfigured
	}
	if id, err := strconv.ParseInt(name, 10, 64); err == nil {
		return id, nil
	}
	return c.identity(ctx, "getChat", map[string]string{"chat_id": name})
}

func (c *Client) GetMe(ctx context.Context) (int64, error) {
	if known := c.me.Load(); known != 0 {
		return known, nil
	}
	id, err := c.identity(ctx, "getMe", struct{}{})
	if err == nil {
		c.me.Store(id)
	}
	return id, err
}

func (c *Client) identity(ctx context.Context, method string, parameters any) (int64, error) {
	result, err := c.reading.raw(ctx, method, parameters)
	if err != nil {
		return 0, err
	}
	var found struct {
		ID *int64 `json:"id"`
	}
	if err := decode(result, &found); err != nil {
		return 0, err
	}
	if found.ID == nil {
		return 0, missing()
	}
	return *found.ID, nil
}

func missing() error { return &contracts.TelegramTransportError{Kind: string(fault.KeyError)} }

func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]contracts.RawUpdate, error) {
	result, err := c.reading.raw(ctx, "getUpdates", struct {
		Offset  int64    `json:"offset"`
		Timeout int64    `json:"timeout"`
		Allowed []string `json:"allowed_updates"`
	}{offset, int64(timeout / time.Second), []string{"message", "callback_query"}})
	if err != nil {
		return nil, err
	}
	var received []struct {
		ID       *int64          `json:"update_id"`
		Message  json.RawMessage `json:"message"`
		Callback json.RawMessage `json:"callback_query"`
	}
	if err := decode(result, &received); err != nil {
		return nil, err
	}
	updates := make([]contracts.RawUpdate, len(received))
	for i, update := range received {
		if update.ID == nil {
			return nil, missing()
		}
		updates[i] = contracts.RawUpdate{ID: *update.ID, Message: present(update.Message), Callback: present(update.Callback)}
	}
	return updates, nil
}

func present(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

func (c *Client) Member(ctx context.Context, chatID, userID int64) (status string, err error) {
	result, err := c.reading.raw(ctx, "getChatMember", map[string]int64{"chat_id": chatID, "user_id": userID})
	if err != nil {
		return "", err
	}
	var member struct {
		Status string `json:"status"`
	}
	err = decode(result, &member)
	return member.Status, err
}

func (c *Client) AnswerCallback(ctx context.Context, id, text string, alert bool) error {
	_, err := c.reading.typed(ctx, func(ctx context.Context) error {
		return c.reading.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: id, Text: text, ShowAlert: alert,
		})
	})
	return err
}

func (c *Client) ClearButtons(ctx context.Context, chatID, messageID int64) error {
	_, err := c.reading.typed(ctx, func(ctx context.Context) error {
		_, err := c.reading.bot.EditMessageReplyMarkup(ctx, &telego.EditMessageReplyMarkupParams{
			ChatID: telego.ChatID{ID: chatID}, MessageID: int(messageID),
			ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}},
		})
		return err
	})
	return err
}

func (c *Client) Typing(ctx context.Context, chatID int64) error {
	_, err := c.reading.typed(ctx, func(ctx context.Context) error {
		return c.reading.bot.SendChatAction(ctx, &telego.SendChatActionParams{
			ChatID: telego.ChatID{ID: chatID}, Action: telego.ChatActionTyping,
		})
	})
	return err
}

func (c *Client) Download(ctx context.Context, fileID string, limit int64) ([]byte, error) {
	result, err := c.reading.raw(ctx, "getFile", map[string]string{"file_id": fileID})
	var refused *contracts.TelegramAPIError
	if errors.As(err, &refused) && refused.HTTPStatus == http.StatusBadRequest {
		return nil, ErrFileRefused
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Path *string `json:"file_path"`
		Size int64   `json:"file_size"`
	}
	if err := decode(result, &file); err != nil {
		return nil, err
	}
	if file.Size > limit {
		return nil, ErrFileTooLarge
	}
	if file.Path == nil {
		return nil, missing()
	}
	return c.reading.fetch(ctx, *file.Path, limit)
}

func (c *caller) fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/file/bot"+c.token+"/"+path, nil)
	if err != nil {
		return nil, &contracts.TelegramTransportError{Kind: invalidURL, NotSent: true}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode/100 != 2 {
		_ = resp.Body.Close()
		return nil, &contracts.TelegramTransportError{Kind: string(fault.HTTPStatusError)}
	}
	data, err := httpx.ReadLimited(resp, limit)
	if errors.Is(err, httpx.ErrTooLarge) {
		return nil, ErrFileTooLarge
	}
	if err != nil {
		return nil, &contracts.TelegramTransportError{Kind: fault.KindOf(httpx.Classify(err))}
	}
	return data, nil
}
