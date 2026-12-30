package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	pollEvery  = time.Second
	mostTries  = 5
	firstDelay = 15 * time.Second
	mostDelay  = 300 * time.Second

	eventSessionSQL = `SELECT session_id FROM tank.agent_sessions WHERE event_id = @event
ORDER BY status = 'OPEN' DESC, opened_at DESC, session_id DESC LIMIT 1`

	itemWaitsSQL = `SELECT count(*) > 0 AND count(seq) = 0 FROM tank.agent_messages
WHERE session_id = @session AND kind = 'INPUT' AND (dedup_key = @key OR starts_with(dedup_key, @key || ':'))`
)

var errSettled = errors.New("the message was settled by somebody else")

type HandlerDeps struct {
	Inbox    *Service
	Sessions contracts.Sessions
	Lost     <-chan struct{}
}

type Handler struct {
	*Service
	sessions contracts.Sessions
	bot      int64
	loop     *workloop.Loop[int64, rows.TelegramMessage]

	mu      sync.Mutex
	stopped chan struct{}
}

func NewHandler(d HandlerDeps) (*Handler, error) {
	s := d.Inbox
	number, _, _ := strings.Cut(s.Gen.Settings().TelegramToken.Reveal(), ":")
	bot, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		bot = 0
	}
	return &Handler{
		Service: s, sessions: d.Sessions, bot: bot,
		loop: &workloop.Loop[int64, rows.TelegramMessage]{
			Name: "inbox", Slots: 1, Poll: pollEvery, Clock: s.Clock, Log: s.Log, Lost: d.Lost,
		},
	}, nil
}

func (h *Handler) Run(ctx context.Context) error {
	stopped := make(chan struct{})
	h.mu.Lock()
	h.stopped = stopped
	h.mu.Unlock()
	defer close(stopped)
	return h.loop.Run(ctx, source{h})
}

func (h *Handler) Drain(ctx context.Context) error {
	h.loop.Drain()
	h.mu.Lock()
	stopped := h.stopped
	h.mu.Unlock()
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

func (h *Handler) Wake()      { h.loop.Wake() }
func (h *Handler) Idle() bool { return h.loop.Idle() }

type source struct{ h *Handler }

var _ workloop.Source[int64, rows.TelegramMessage] = source{}

func (s source) Due(ctx context.Context, now time.Time, busy []int64, n int) ([]rows.TelegramMessage, error) {
	return telegramdb.NewIncoming(ctx, s.h.Store, now, busy, n)
}

func (source) Key(row rows.TelegramMessage) int64 { return row.ID }

func (s source) Do(ctx context.Context, row rows.TelegramMessage) workloop.Outcome {
	if err := s.h.handle(ctx, row); err != nil && !errors.Is(err, errSettled) {
		return workloop.Retry(err)
	}
	return workloop.Done()
}

func (source) Later(context.Context, rows.TelegramMessage, time.Time) error { return nil }

func (s source) Fail(ctx context.Context, row rows.TelegramMessage, class string, final bool, retryAfter time.Duration) error {
	return s.h.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		wait := max(workloop.Delay(int(row.Attempts)+1, firstDelay, mostDelay), retryAfter)
		attempts, err := telegramdb.RetryIncoming(ctx, tx, row.ID, class, s.h.Clock.Now().Add(wait))
		if err != nil || !final && attempts < mostTries {
			return err
		}
		refused, err := telegramdb.SetIncoming(ctx, tx, row.ID, rows.TelegramRefused, nil, nil, nil, class)
		if err != nil || !refused {
			return err
		}
		waits, err := s.h.awaitsAnswer(ctx, tx, row)
		if err != nil || !waits {
			return err
		}
		return s.h.say(ctx, tx, row, tgformat.PlainChunks(notHandledText, tgformat.MessageLimit))
	})
}

func (h *Handler) awaitsAnswer(ctx context.Context, tx store.Tx, row rows.TelegramMessage) (bool, error) {
	asked, err := read(row)
	if err != nil || !h.isOurs(row.ChatID) {
		return false, nil
	}
	if tooLarge(asked.message) || h.repliesToBot(asked.message) {
		return true, nil
	}
	if row.ReplyTo == nil {
		return false, nil
	}
	replied, err := telegramdb.ByMessage(ctx, tx, row.ChatID, *row.ReplyTo)
	return replied != nil, err
}

func (h *Handler) repliesToBot(message record.Record) bool {
	from, known := record.Int(record.Map(record.Map(message, "reply_to_message"), "from"), "id")
	return known && from == h.bot
}

type target struct {
	session, event, item *string
	refusal, reason      string
}

func refusal(text, reason string) target { return target{refusal: text, reason: reason} }

func (h *Handler) handle(ctx context.Context, row rows.TelegramMessage) error {
	asked, err := read(row)
	if err != nil {
		return err
	}
	var to target
	switch {
	case !h.isOurs(row.ChatID):
	case tooLarge(asked.message):
		to = refusal(tooLargeText, reasonTooLarge)
	case asksInReply(asked.message):
		if to, err = h.route(ctx, asked); err != nil {
			return err
		}
	}
	switch {
	case to.refusal != "":
		return h.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return h.refuse(ctx, tx, row, to) })
	case to.session != nil:
		return h.ask(ctx, asked, to)
	}
	return h.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return settle(ctx, tx, row.ID, rows.TelegramHandled, to)
	})
}

func settle(ctx context.Context, tx store.Tx, id int64, status rows.TelegramStatus, to target) error {
	changed, err := telegramdb.SetIncoming(ctx, tx, id, status, to.session, to.item, to.event, to.reason)
	if err == nil && !changed {
		return errSettled
	}
	return err
}

func (h *Handler) refuse(ctx context.Context, tx store.Tx, row rows.TelegramMessage, to target) error {
	row.SessionID, row.EventID, row.ItemID = to.session, to.event, to.item
	if err := h.say(ctx, tx, row, tgformat.PlainChunks(to.refusal, tgformat.MessageLimit)); err != nil {
		return err
	}
	return settle(ctx, tx, row.ID, rows.TelegramRefused, to)
}

func (h *Handler) route(ctx context.Context, asked question) (target, error) {
	var replied *rows.TelegramMessage
	var err error
	if asked.row.ReplyTo != nil {
		replied, err = telegramdb.ByMessage(ctx, h.Store, asked.row.ChatID, *asked.row.ReplyTo)
		if err != nil {
			return target{}, err
		}
	}
	if replied == nil {
		return h.unmatched(asked, false), nil
	}
	to := target{session: replied.SessionID, event: replied.EventID, item: replied.ItemID}
	switch replied.Kind {
	case rows.TelegramCard:
		to.session, err = h.cardSession(ctx, *replied)
	case rows.TelegramItem:
		return h.itemTarget(ctx, asked, *replied.ItemID)
	case rows.TelegramAnswer, rows.TelegramFile:
		if to.session == nil && to.item != nil {
			return h.itemTarget(ctx, asked, *to.item)
		}
	case rows.TelegramQuestion:
	default:
		if to.event == nil || replied.DedupKey != rows.TelegramKeyFullReport(*to.event) {
			to.session = nil
		}
	}
	if err != nil || to.session != nil {
		return to, err
	}
	return h.unmatched(asked, replied.Direction == rows.Out), nil
}

func (h *Handler) unmatched(asked question, ours bool) target {
	switch {
	case !ours && !h.repliesToBot(asked.message):
		return target{}
	case h.isOps(asked.row.ChatID):
		return refusal(opsUnmatchedText, reasonUnmatched)
	}
	return refusal(noSessionText, reasonUnmatched)
}

func (h *Handler) cardSession(ctx context.Context, replied rows.TelegramMessage) (*string, error) {
	card, err := eventsdb.Card(ctx, h.Store, *replied.EventID, *replied.CardVersion)
	if err != nil || card != nil && card.SessionID != nil {
		if card != nil {
			return card.SessionID, err
		}
		return nil, err
	}
	session, found, err := store.One[string](ctx, h.Store, eventSessionSQL, pgx.NamedArgs{"event": *replied.EventID})
	if err != nil || !found {
		return nil, err
	}
	return &session, nil
}

func (h *Handler) itemTarget(ctx context.Context, asked question, itemID string) (target, error) {
	item, err := newsdb.Get(ctx, h.Store, itemID)
	if err != nil {
		return target{}, err
	}
	if item == nil {
		return h.unmatched(asked, true), nil
	}
	status := item.Status
	if item.SessionID != nil {
		waits, _, err := store.One[bool](ctx, h.Store, itemWaitsSQL, pgx.NamedArgs{
			"session": *item.SessionID, "key": contracts.KeyItem(itemID, 0),
		})
		if err != nil {
			return target{}, err
		}
		if !waits {
			return target{session: item.SessionID, item: &itemID}, nil
		}
		status = rows.ItemNew
	}
	to := refusal(withoutSession(status))
	to.item = &itemID
	return to, nil
}

func (h *Handler) ask(ctx context.Context, asked question, to target) error {
	known, err := h.sessions.Session(ctx, h.Store, *to.session)
	if err != nil {
		return err
	}
	if known != nil && to.event == nil {
		to.event = known.EventID
	}
	content := asked.content
	content.Files = nil
	if file := media(asked.message); file != nil && known != nil && known.Status != rows.SessionClosed {
		file.Path = h.uploadPath(*to.session, asked.row.ID, 0, file.Filename)
		file.Size, err = h.fetch(ctx, file.FileID, file.Path)
		if fault.KindOf(err) == tooLargeKind {
			large := refusal(tooLargeText, reasonTooLarge)
			return h.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				return h.refuse(ctx, tx, asked.row, large)
			})
		}
		if err != nil {
			return err
		}
		content.Files = []rows.QuestionFile{*file}
	}
	passed := false
	err = h.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		passed, err = h.pass(ctx, tx, asked.row, content, to, known != nil)
		return err
	})
	if err == nil && passed && h.Client != nil {
		_ = h.Client.Typing(ctx, asked.row.ChatID)
	}
	return err
}

func (h *Handler) pass(
	ctx context.Context, tx store.Tx, row rows.TelegramMessage, content rows.QuestionContent, to target, known bool,
) (passed bool, err error) {
	payload, err := json.Marshal(rows.QuestionPayload{
		Kind: string(contracts.UserQuestion), SessionID: *to.session, QuestionID: row.ID,
	})
	if err != nil {
		return false, err
	}
	posted, err := h.sessions.Post(ctx, tx, contracts.Input{
		To: contracts.Address{SessionID: *to.session, Question: true}, Kind: contracts.UserQuestion,
		Key: contracts.KeyQuestion(row.ID), Payload: payload,
	})
	var refused *contracts.PostRefused
	if errors.As(err, &refused) {
		to.refusal, to.reason = refused.Text, reasonArchived
		if !known {
			to.session, to.reason = nil, reasonNoSession
		}
		return false, h.refuse(ctx, tx, row, to)
	}
	if err != nil {
		return false, err
	}
	session, err := h.sessions.Session(ctx, tx, posted.SessionID)
	if err != nil {
		return false, err
	}
	to.session = &posted.SessionID
	if session != nil && session.EventID != nil {
		to.event = session.EventID
	}
	if len(content.Files) > 0 {
		stored, err := json.Marshal(content)
		if err != nil {
			return false, err
		}
		if err := telegramdb.SetContent(ctx, tx, row.ID, stored); err != nil {
			return false, err
		}
	}
	return true, settle(ctx, tx, row.ID, rows.TelegramHandled, to)
}
