package opsnotice

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	stallAlarm = "agent_stall_alarm_min"
	queueAlarm = "agent_queue_alarm_min"

	defaultStallMinutes  = 15
	defaultQueueMinutes  = 30
	defaultReadAlarm     = 0.1
	defaultLowDiskGiB    = 10
	defaultHeartbeatTime = "08:00"

	productionMarket = "mkt"
	checkTimeout     = 10 * time.Second
	stepTimeout      = time.Minute
)

type RunningItems interface {
	Running() int
}

type Deps struct {
	Store      *store.Store
	Gen        *config.Generation
	Log        *slog.Logger
	Outbox     contracts.Outbox
	ClickHouse *clickhouse.Client
	Items      RunningItems
	OpsChat    int64
}

type space struct {
	free, total uint64
}

type feed struct {
	source, key, label string
}

type limit struct {
	name, label string
	window      time.Duration
}

type Notices struct {
	store   *store.Store
	log     *slog.Logger
	outbox  contracts.Outbox
	items   RunningItems
	chat    int64
	entries bool
	names   map[string]string

	stall, queue limit

	hour, minute int
	feeds        []feed
	readAlarm    float64
	lowDisk      float64
	dataDir      string
	disk         func(path string) (space, error)
	market       *clickhouse.Client
	checkDeletes bool
	checkTimeout time.Duration
}

var _ contracts.Notices = (*Notices)(nil)

func New(d Deps) (*Notices, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	settings := d.Gen.Settings()
	n := &Notices{
		store: d.Store, log: d.Log.With(redact.LoggerKey, "tank.opsnotice"), outbox: d.Outbox,
		items: d.Items, chat: d.OpsChat, names: map[string]string{},
		entries:   settings.OpsProgressEnabled && !settings.Replay && d.OpsChat != 0,
		stall:     limitOf(stallAlarm, d.Gen.ThresholdFloat(stallAlarm, defaultStallMinutes)),
		queue:     limitOf(queueAlarm, d.Gen.ThresholdFloat(queueAlarm, defaultQueueMinutes)),
		readAlarm: d.Gen.ThresholdFloat("source_failed_read_alarm", defaultReadAlarm),
		lowDisk:   d.Gen.ThresholdFloat("disk_free_low_gib", defaultLowDiskGiB),
		dataDir:   settings.DataDir, disk: diskSpace,
		market: d.ClickHouse, checkTimeout: checkTimeout,
		checkDeletes: d.ClickHouse != nil && d.ClickHouse.Database() == productionMarket,
	}
	if err := n.setHeartbeatTime(d.Gen.Thresholds()["heartbeat_utc"]); err != nil {
		return nil, err
	}
	return n, n.readSources(d.Gen)
}

func limitOf(name string, minutes float64) limit {
	return limit{
		name: name, label: strconv.FormatFloat(minutes, 'f', -1, 64), window: time.Duration(minutes * float64(time.Minute)),
	}
}

func (n *Notices) setHeartbeatTime(value any) error {
	text := defaultHeartbeatTime
	if value != nil {
		text = record.PyStr(value)
	}
	hour, minute, _ := strings.Cut(text, ":")
	var errHour, errMinute error
	n.hour, errHour = strconv.Atoi(hour)
	n.minute, errMinute = strconv.Atoi(minute)
	if errHour != nil || errMinute != nil {
		return fault.Value("heartbeat_utc must look like 08:00, not %s", text)
	}
	return nil
}

func (n *Notices) Steps() []workloop.Step {
	return []workloop.Step{
		{Name: "agent stall", Every: time.Minute, Timeout: stepTimeout, Run: n.checkStall},
		{Name: "heartbeat", Every: time.Minute, Timeout: stepTimeout, Run: n.heartbeat},
	}
}

func (n *Notices) EntryErrors(
	ctx context.Context, tx store.Tx, sourceID, feedURL string, errs []contracts.EntryError, now time.Time,
) error {
	if !n.entries || len(errs) == 0 {
		return nil
	}
	var distinct []contracts.EntryError
	var keys []string
	known := map[string]bool{}
	for _, e := range errs {
		key, err := entryerrors.Key(sourceID, feedURL, e)
		if err != nil {
			return err
		}
		if !known[key] {
			known[key] = true
			keys, distinct = append(keys, key), append(distinct, e)
		}
	}
	key, err := entryerrors.NoticeKey(sourceID, keys, now)
	if err != nil {
		return err
	}
	message := entryerrors.Notice{
		SourceID: sourceID, SourceName: n.names[sourceID], FeedURL: feedURL, SeenAt: now, Errors: distinct,
	}.Message()
	content := rows.NoticeContent{Text: message.Text}
	if message.Document != nil {
		content.Document, content.Filename = &message.Document.Text, message.Document.Filename
	}
	return n.send(ctx, tx, contracts.OutMessage{Key: key, Content: content})
}

func (n *Notices) DeliveryFailed(ctx context.Context, tx store.Tx, messageID int64, decisionID string) error {
	return n.send(ctx, tx, contracts.OutMessage{
		Key:     rows.TelegramKeyDeliveryFailed(messageID),
		Content: rows.NoticeContent{Text: "Delivery failed: " + decisionID},
	})
}

func (n *Notices) DateDecided(
	ctx context.Context, tx store.Tx, decision rows.Decision, statement, milestone string,
) error {
	outcome := "не отправлено"
	if decision.Send {
		outcome = "отправлено"
	}
	return n.send(ctx, tx, contracts.OutMessage{
		Key: "date-decided:" + decision.DecisionID, EventID: decision.EventID, SessionID: decision.SessionID,
		Content: rows.NoticeContent{Text: strings.Join([]string{
			"TANK OPS · Решение по дате", "История: " + statement, "Дата: " + milestone,
			"Решение: " + outcome, "Причина: " + decision.Reason,
		}, "\n")},
	})
}

const failedInputSQL = `SELECT s.event_id, (SELECT m.id FROM tank.agent_messages m
	WHERE m.session_id = s.session_id AND m.kind = 'INPUT' AND m.seq IS NOT NULL ORDER BY m.seq DESC LIMIT 1) AS message
FROM tank.agent_sessions s WHERE s.session_id = @session`

var inputNames = map[contracts.InputKind]string{
	contracts.NewItem:      "статья",
	contracts.ItemAdded:    "статья",
	contracts.Milestone:    "дата",
	contracts.Continue:     "продолжение разбора",
	contracts.UserQuestion: "вопрос читателя",
}

func (n *Notices) InputFailed(
	ctx context.Context, tx store.Tx, sessionID string, kind contracts.InputKind, class string,
) error {
	input, found, err := store.One[struct {
		EventID string
		Message *int64
	}](ctx, tx, failedInputSQL, pgx.NamedArgs{"session": sessionID})
	if err != nil {
		return err
	}
	if !found || input.Message == nil {
		return fault.Runtime("Agent session %s has no input that could fail", sessionID)
	}
	return n.send(ctx, tx, contracts.OutMessage{
		Key: rows.TelegramKeyTurnFailed(*input.Message), EventID: input.EventID, SessionID: sessionID,
		Content: rows.NoticeContent{Text: strings.Join([]string{
			"TANK OPS · Агент не обработал сообщение", "Сообщение: " + inputNames[kind],
			"История: " + input.EventID, "Ошибка: " + class,
		}, "\n")},
	})
}

func (n *Notices) send(ctx context.Context, tx store.Tx, m contracts.OutMessage) error {
	if n.chat == 0 {
		return nil
	}
	m.Kind, m.ChatID = rows.TelegramNotice, n.chat
	_, _, err := n.outbox.Enqueue(ctx, tx, m)
	return err
}
