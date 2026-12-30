package outbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const (
	parseHTML    = "HTML"
	captionLimit = 1024
	reasonLimit  = 240
	textFile     = "text/plain"
	previewName  = "token-context-diff.png"
	previewType  = "image/png"
	unchanged    = "message is not modified"

	alertSQL = `SELECT text, source_url, item_id FROM tank.decisions WHERE decision_id = @decision AND send`

	proposalSQL = `SELECT s.token_id, s.markdown, coalesce(s.reason, '') AS reason, coalesce(b.markdown, '') AS before
FROM tank.token_sheets s
LEFT JOIN tank.token_sheets b ON b.token_id = s.token_id AND b.revision = s.base_revision AND b.status = 'APPROVED'
WHERE s.sheet_id = @sheet`
)

type delivered struct {
	messageID int64
	file      string
}

func (l *lane) deliver(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	if row.ChatID == 0 {
		return delivered{}, fault.Value("Telegram token and destination must be configured")
	}
	switch row.Kind {
	case rows.TelegramAlert:
		return l.sendAlert(ctx, row)
	case rows.TelegramItem:
		return l.sendItem(ctx, row)
	case rows.TelegramNotice:
		return l.sendNotice(ctx, row)
	case rows.TelegramAnswer:
		return l.sendAnswer(ctx, row)
	case rows.TelegramFile:
		return l.sendFile(ctx, row)
	case rows.TelegramSheetProposal:
		return l.sendProposal(ctx, row)
	}
	return delivered{}, fault.Value("Delivery subject does not exist")
}

func arrived(receipt contracts.TelegramReceipt, err error) (delivered, error) {
	return delivered{messageID: receipt.MessageID}, err
}

type alert struct {
	Text              string
	SourceURL, ItemID *string
}

func (l *lane) alert(ctx context.Context, q store.Querier, row rows.TelegramMessage) (alert, error) {
	if row.DecisionID == nil {
		return alert{}, fault.Value("Delivery subject does not exist")
	}
	decision, found, err := store.One[alert](ctx, q, alertSQL, pgx.NamedArgs{"decision": row.DecisionID})
	if err == nil && !found {
		err = fault.Value("Delivery subject does not exist")
	}
	return decision, err
}

func (l *lane) sendAlert(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	decision, err := l.alert(ctx, l.Store, row)
	if err != nil {
		return delivered{}, err
	}
	return arrived(l.alertRequest(ctx, row, decision))
}

func (l *lane) alertRequest(
	ctx context.Context, row rows.TelegramMessage, decision alert,
) (contracts.TelegramReceipt, error) {
	url := ""
	if decision.SourceURL != nil {
		url = *decision.SourceURL
	}
	return l.Client.SendText(ctx, contracts.TextMessage{
		ChatID: row.ChatID, Text: tgformat.AlertHTML(decision.Text, url), ParseMode: parseHTML, ReplyTo: row.ReplyTo,
	})
}

func (l *lane) sendItem(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	if row.ItemID == nil {
		return delivered{}, fault.Value("Delivery subject does not exist")
	}
	html, err := l.OpsCards.Render(ctx, l.Store, *row.ItemID, l.Clock.Now())
	if err != nil {
		return delivered{}, err
	}
	content := sha256.Sum256([]byte(html))
	if row.MessageID != nil && l.seen.is(row.ID, content) {
		return delivered{messageID: *row.MessageID}, nil
	}
	defer l.holdFor(opsSpacing)
	sent, err := l.itemRequest(ctx, row, html)
	if err != nil {
		l.seen.forget(row.ID)
	} else {
		l.seen.keep(row.ID, content)
	}
	return sent, err
}

func (l *lane) itemRequest(ctx context.Context, row rows.TelegramMessage, html string) (delivered, error) {
	if row.MessageID == nil {
		return arrived(l.Client.SendText(ctx, contracts.TextMessage{
			ChatID: row.ChatID, Text: html, ParseMode: parseHTML, DisableNotification: true,
		}))
	}
	err := l.Client.EditText(ctx, row.ChatID, *row.MessageID, html)
	if refused := refusal(err); refused != nil && refused.HTTPStatus == http.StatusBadRequest &&
		strings.Contains(strings.ToLower(refused.Description), unchanged) {
		err = nil
	}
	return delivered{messageID: *row.MessageID}, err
}

func refusal(err error) *contracts.TelegramAPIError {
	var refused *contracts.TelegramAPIError
	if errors.As(err, &refused) {
		return refused
	}
	return nil
}

func (l *lane) sendNotice(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	var content rows.NoticeContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return delivered{}, err
	}
	text, mode := content.Text, content.ParseMode
	if mode == "" {
		text, mode = tgformat.EscapeHTML(text), parseHTML
	}
	if content.Document != nil {
		return arrived(l.Client.SendDocument(ctx, contracts.FileMessage{
			ChatID: row.ChatID, Filename: content.Filename, ContentType: textFile, Content: []byte(*content.Document),
			Caption: text, ParseMode: mode,
		}))
	}
	return arrived(l.Client.SendText(ctx, contracts.TextMessage{ChatID: row.ChatID, Text: text, ParseMode: mode}))
}

func (l *lane) sendAnswer(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	var content rows.AnswerContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return delivered{}, err
	}
	message := contracts.TextMessage{ChatID: row.ChatID, Text: content.Text, ReplyTo: row.ReplyTo, AllowMissingReply: true}
	if len(content.Entities) > 0 {
		if err := json.Unmarshal(content.Entities, &message.Entities); err != nil {
			return delivered{}, err
		}
	}
	receipt, err := l.Client.SendText(ctx, message)
	if refused := refusal(err); refused != nil && refused.HTTPStatus == http.StatusBadRequest && len(message.Entities) > 0 {
		l.log(ctx, slog.LevelWarn, "Telegram rejected answer formatting; sending it as plain text", row)
		message.Entities = nil
		receipt, err = l.Client.SendText(ctx, message)
	}
	return arrived(receipt, err)
}

func (l *lane) sendFile(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	var content rows.FileContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return delivered{}, err
	}
	data, err := os.ReadFile(content.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return delivered{}, fault.Wrap(fault.FileNotFoundError, nil, "The file to send does not exist")
	case err != nil:
		return delivered{}, fault.Wrap(fault.OSError, nil, "The file to send cannot be read")
	}
	sent, err := arrived(l.Client.SendDocument(ctx, contracts.FileMessage{
		ChatID: row.ChatID, Filename: content.Filename, ContentType: content.MIME, Content: data,
		Caption: tgformat.UTF16Prefix(content.Caption, captionLimit), ReplyTo: row.ReplyTo, AllowMissingReply: true,
	}))
	sent.file = content.Path
	return sent, err
}

type proposal struct {
	TokenID, Markdown, Reason, Before string
}

func (l *lane) sendProposal(ctx context.Context, row rows.TelegramMessage) (delivered, error) {
	if row.SheetID == nil {
		return delivered{}, fault.Value("Missing token context proposal")
	}
	sheet, found, err := store.One[proposal](ctx, l.Store, proposalSQL, pgx.NamedArgs{"sheet": *row.SheetID})
	if err != nil {
		return delivered{}, err
	}
	if !found {
		return delivered{}, fault.Value("Missing token context proposal")
	}
	return arrived(l.proposalRequest(ctx, row.ChatID, *row.SheetID, sheet))
}

func (l *lane) proposalRequest(
	ctx context.Context, chat, sheetID int64, sheet proposal,
) (contracts.TelegramReceipt, error) {
	preview, err := l.TokenSheets.DiffPNG(ctx, sheet.TokenID, sheet.Before, sheet.Markdown)
	if err != nil {
		return contracts.TelegramReceipt{}, err
	}
	type button struct {
		Text string `json:"text"`
		Data string `json:"callback_data"`
	}
	id := strconv.FormatInt(sheetID, 10)
	buttons, err := json.Marshal(map[string][][]button{
		"inline_keyboard": {{{"Approve", "tc:approve:" + id}, {"Agree", "tc:agree:" + id}}},
	})
	if err != nil {
		return contracts.TelegramReceipt{}, err
	}
	return l.Client.SendPhoto(ctx, contracts.FileMessage{
		ChatID: chat, Filename: previewName, ContentType: previewType, Content: preview, Caption: pytext.Slice(sheet.Reason, 0, reasonLimit),
		ReplyMarkup: buttons,
	})
}

const (
	day              = 24 * time.Hour
	entryErrorPrefix = "entry-errors:"
)

func tooOld(row rows.TelegramMessage, now time.Time) bool {
	limit := day
	switch {
	case row.Kind == rows.TelegramItem:
		return false
	case row.Kind == rows.TelegramSheetProposal, strings.HasPrefix(row.DedupKey, entryErrorPrefix):
		limit = 7 * day
	}
	return !now.Before(row.CreatedAt.Add(limit))
}
