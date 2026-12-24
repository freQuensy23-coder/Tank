package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	updatesWait = 20 * time.Second
	cyclePause  = 5 * time.Second

	callbackPrefix = "tc:"
	alertLimit     = 190

	invalidActionText = "Invalid token-context action"
	onlyOpsText       = "Only Tank Ops may apply token context"
	adminOnlyText     = "Tank Ops administrator approval required"
	noProposalText    = "Token-context proposal not found"
)

type ReceiverDeps struct {
	Inbox       *Service
	TokenSheets contracts.TokenSheets
	Stored      func()
}

type Receiver struct {
	*Service
	sheets contracts.TokenSheets
	stored func()
	offset int64
}

func NewReceiver(d ReceiverDeps) (*Receiver, error) {
	if d.Stored == nil {
		d.Stored = func() {}
	}
	return &Receiver{Service: d.Inbox, sheets: d.TokenSheets, stored: d.Stored}, nil
}

func (r *Receiver) Run(ctx context.Context) error {
	if r.Client == nil || r.AlertsChat == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	for ctx.Err() == nil {
		site, err := guarded(func() error { return r.poll(ctx) })
		if err == nil || ctx.Err() != nil {
			continue
		}
		pause := cyclePause
		var retryable fault.Retryable
		if errors.As(err, &retryable) {
			pause = max(pause, retryable.RetryAfter())
		}
		message := "Telegram inbox cycle failed"
		var refused *contracts.TelegramAPIError
		if errors.As(err, &refused) && refused.HTTPStatus == http.StatusConflict {
			message = "Another process reads the updates of this Telegram bot (HTTP 409)"
		}
		r.Log.ErrorContext(ctx, message, "class", fault.KindOf(err), "at", site)
		_ = r.Clock.Sleep(ctx, pause)
	}
	return ctx.Err()
}

func (r *Receiver) poll(ctx context.Context) error {
	updates, err := r.Client.GetUpdates(ctx, r.offset, updatesWait)
	if err != nil {
		return err
	}
	next := r.offset
	for _, update := range updates {
		if update.Callback != nil {
			if site, err := guarded(func() error { return r.callback(ctx, update.Callback) }); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				r.Log.ErrorContext(ctx, "Token-context callback in update "+strconv.FormatInt(update.ID, 10)+
					" failed and was skipped", "class", fault.KindOf(err), "at", site)
			}
		}
		if update.Message != nil {
			if err := r.receive(ctx, update); err != nil {
				return err
			}
		}
		next = max(next, update.ID+1)
	}
	r.offset = next
	return nil
}

func (r *Receiver) receive(ctx context.Context, update contracts.RawUpdate) error {
	message, err := record.DecodeRecord(update.Message)
	if err != nil {
		r.Log.WarnContext(ctx, "A Telegram message cannot be read and was dropped", "update", update.ID, "class", fault.KindOf(err))
		return nil
	}
	chat, inChat := record.Int(record.Map(message, "chat"), "id")
	id, numbered := record.Int(message, "message_id")
	if !inChat || !numbered || !r.isOurs(chat) || !asksInReply(message) && !tooLarge(message) {
		return nil
	}
	content, err := json.Marshal(rows.QuestionContent{Message: update.Message})
	if err != nil {
		return err
	}
	row := rows.TelegramMessage{
		Direction: rows.In, Kind: rows.TelegramQuestion, DedupKey: rows.TelegramKeyIncoming(chat, id), ChatID: chat,
		MessageID: &id, Content: content, CreatedAt: r.Clock.Now(),
	}
	if replied, ok := record.Int(record.Map(message, "reply_to_message"), "message_id"); ok {
		row.ReplyTo = &replied
	}
	return r.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, inserted, err := telegramdb.Receive(ctx, tx, row)
		if err == nil && inserted {
			tx.AfterCommit(func(context.Context) { r.stored() })
		}
		return err
	})
}

func (r *Receiver) callback(ctx context.Context, raw json.RawMessage) error {
	callback, err := record.DecodeRecord(raw)
	if err != nil {
		return err
	}
	data := record.Str(callback, "data")
	if !strings.HasPrefix(data, callbackPrefix) {
		return nil
	}
	id := record.PyStr(callback["id"])
	parts := strings.SplitN(data, ":", 3)
	if len(parts) != 3 || parts[1] != "approve" && parts[1] != "agree" {
		return r.answer(ctx, id, invalidActionText, true)
	}
	message := record.Map(callback, "message")
	chat, _ := record.Int(record.Map(message, "chat"), "id")
	messageID, shown := record.Int(message, "message_id")
	user, _ := record.Int(record.Map(callback, "from"), "id")
	if user == 0 || !r.isOps(chat) || !shown {
		return r.answer(ctx, id, onlyOpsText, true)
	}
	status, err := r.Client.Member(ctx, chat, user)
	if err != nil {
		return err
	}
	if status != "administrator" && status != "creator" {
		return r.answer(ctx, id, adminOnlyText, true)
	}
	text, applied := noProposalText, false
	if sheet, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
		if text, applied, err = r.sheets.Decide(ctx, sheet, chat, messageID, user); err != nil {
			return err
		}
	}
	if !applied {
		return r.answer(ctx, id, pytext.Slice(text, 0, alertLimit), true)
	}
	if err := r.answer(ctx, id, text, false); err != nil {
		return err
	}
	return r.Client.ClearButtons(ctx, chat, messageID)
}

func (r *Receiver) answer(ctx context.Context, id, text string, alert bool) error {
	err := r.Client.AnswerCallback(ctx, id, text, alert)
	var refused *contracts.TelegramAPIError
	if errors.As(err, &refused) {
		r.Log.WarnContext(ctx, "Telegram refused the answer to a callback query", "status", refused.HTTPStatus)
		return nil
	}
	return err
}
