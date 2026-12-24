package telegram

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/mymmrac/telego"
	ta "github.com/mymmrac/telego/telegoapi"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
)

type textParameters struct {
	ChatID              int64                     `json:"chat_id"`
	Text                string                    `json:"text"`
	ParseMode           string                    `json:"parse_mode,omitempty"`
	Entities            []contracts.MessageEntity `json:"entities,omitempty"`
	LinkPreview         telego.LinkPreviewOptions `json:"link_preview_options"`
	Reply               *telego.ReplyParameters   `json:"reply_parameters,omitempty"`
	DisableNotification bool                      `json:"disable_notification,omitempty"`
}

type richParameters struct {
	ChatID int64                   `json:"chat_id"`
	Rich   json.RawMessage         `json:"rich_message"`
	Reply  *telego.ReplyParameters `json:"reply_parameters,omitempty"`
}

func replyTo(message *int64, allowMissing bool) *telego.ReplyParameters {
	if message == nil {
		return nil
	}
	return &telego.ReplyParameters{MessageID: int(*message), AllowSendingWithoutReply: allowMissing}
}

func (c *Client) forReader(reader bool) *caller {
	if reader {
		return c.reading
	}
	return c.sending
}

func (c *Client) SendText(ctx context.Context, m contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return receipt(c.forReader(m.AllowMissingReply).raw(ctx, "sendMessage", textParameters{
		ChatID: m.ChatID, Text: m.Text, ParseMode: m.ParseMode, Entities: m.Entities,
		LinkPreview: telego.LinkPreviewOptions{IsDisabled: true}, Reply: replyTo(m.ReplyTo, m.AllowMissingReply),
		DisableNotification: m.DisableNotification,
	}))
}

func (c *Client) SendRich(
	ctx context.Context, chatID int64, rich json.RawMessage, reply *int64,
) (contracts.TelegramReceipt, error) {
	return receipt(c.sending.raw(ctx, "sendRichMessage", richParameters{chatID, rich, replyTo(reply, false)}))
}

func (c *Client) EditText(ctx context.Context, chatID, messageID int64, html string) error {
	_, err := c.sending.typed(ctx, func(ctx context.Context) error {
		_, err := c.sending.bot.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: telego.ChatID{ID: chatID}, MessageID: int(messageID), Text: html, ParseMode: telego.ModeHTML,
			LinkPreviewOptions: &telego.LinkPreviewOptions{IsDisabled: true},
		})
		return err
	})
	return err
}

func (c *Client) SendDocument(ctx context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return receipt(c.forReader(m.AllowMissingReply).upload(ctx, "sendDocument", "document", m))
}

func (c *Client) SendPhoto(ctx context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return receipt(c.forReader(m.AllowMissingReply).upload(ctx, "sendPhoto", "photo", m))
}

func (c *caller) upload(ctx context.Context, method, field string, m contracts.FileMessage) (json.RawMessage, error) {
	fields := map[string]string{"chat_id": strconv.FormatInt(m.ChatID, 10)}
	for name, value := range map[string]string{
		"caption": m.Caption, "parse_mode": m.ParseMode, "reply_markup": string(m.ReplyMarkup),
	} {
		if value != "" {
			fields[name] = value
		}
	}
	if m.ReplyTo != nil {
		reply, err := json.Marshal(replyTo(m.ReplyTo, m.AllowMissingReply))
		if err != nil {
			return nil, err
		}
		fields["reply_parameters"] = string(reply)
	}
	data, err := constructor{}.MultipartRequest(fields, map[string]ta.NamedReader{field: newUpload(m)})
	if err != nil {
		return nil, err
	}
	return c.post(ctx, method, data)
}

func receipt(result json.RawMessage, err error) (contracts.TelegramReceipt, error) {
	if err != nil {
		return contracts.TelegramReceipt{}, err
	}
	var sent struct {
		MessageID *int64 `json:"message_id"`
		Date      *int64 `json:"date"`
		Reply     *struct {
			MessageID *int64 `json:"message_id"`
		} `json:"reply_to_message"`
	}
	if err := decode(result, &sent); err != nil {
		return contracts.TelegramReceipt{}, err
	}
	if sent.MessageID == nil {
		return contracts.TelegramReceipt{}, missing()
	}
	made := contracts.TelegramReceipt{MessageID: *sent.MessageID, Date: sent.Date}
	if sent.Reply != nil {
		made.ReplyToMessageID = sent.Reply.MessageID
	}
	return made, nil
}
