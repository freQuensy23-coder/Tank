//go:build integration

package opsnotice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type outbox struct{ contracts.Outbox }

func (outbox) Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (int64, bool, error) {
	content, err := json.Marshal(m.Content)
	if err != nil {
		return 0, false, err
	}
	optional := func(text string) *string {
		if text == "" {
			return nil
		}
		return &text
	}
	return telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: m.Kind, DedupKey: m.Key, ChatID: m.ChatID, EventID: optional(m.EventID),
		SessionID: optional(m.SessionID), Content: content, CreatedAt: testkit.Now(),
	})
}

type running int

func (r running) Running() int { return int(r) }

type world struct {
	t     *testing.T
	ctx   context.Context
	admin *pgx.Conn
	*Notices
}

func newWorld(t *testing.T, d Deps) *world {
	t.Helper()
	d.Store, d.Outbox, d.OpsChat = testkit.Postgres(t), outbox{}, opsChat
	return &world{t: t, ctx: testkit.Context(t), admin: testkit.Admin(t, d.Store), Notices: newNotices(t, d)}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) in(work func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	if err := w.store.InTx(w.ctx, work); err != nil {
		w.t.Fatal(err)
	}
}

type notice struct {
	DedupKey           string
	ChatID             int64
	Status             rows.TelegramStatus
	EventID, SessionID *string
	Content            json.RawMessage
}

func (w *world) notices() []notice {
	w.t.Helper()
	found, err := store.Collect[notice](w.ctx, w.store, `SELECT dedup_key, chat_id, status, event_id, session_id, content
		FROM tank.telegram_messages WHERE kind = 'NOTICE' ORDER BY id`, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return found
}

func (w *world) one() (key string, content rows.NoticeContent) {
	w.t.Helper()
	found := w.notices()
	if len(found) != 1 {
		w.t.Fatalf("%d notices instead of one", len(found))
	}
	if found[0].ChatID != opsChat || found[0].Status != rows.TelegramPending {
		w.t.Errorf("got %+v", found[0])
	}
	if err := json.Unmarshal(found[0].Content, &content); err != nil {
		w.t.Fatal(err)
	}
	return found[0].DedupKey, content
}

func (w *world) event(id string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
		VALUES ($1, 's', 'OPEN', now(), now())`, id)
}

func (w *world) session(id, event string, started *time.Time) {
	w.t.Helper()
	if event == "" {
		event = "EVT-" + id
		w.event(event)
	}
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, turn_started_at,
		sheet_revisions, model, prompt_version) VALUES ($1, $2, 'OPEN', now(), now(), $3, '{}', 'm', 'p')`,
		id, event, started)
}

func (w *world) news(session, key string, seq *int, at time.Time) {
	w.t.Helper()
	w.message(session, "INPUT", key, seq, at)
	w.exec(`UPDATE tank.agent_messages SET priority = $1 WHERE session_id = $2 AND dedup_key = $3`, rows.NewsPriority, session, key)
}

func (w *world) decision(d rows.Decision) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, milestone_id, send, text, source_url,
		reason, model, prompt_version, build, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'm', 'p', 'b', $11)`,
		d.DecisionID, d.EventID, d.SessionID, d.NewsKey, d.ItemID, d.MilestoneID, d.Send, d.Text, d.SourceURL, d.Reason, d.CreatedAt)
}

func (w *world) message(session, kind, key string, seq *int, at time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content, created_at)
		VALUES ($1, $2, $3, nullif($4, ''), '{}', $5)`, session, seq, kind, key, at)
}

func minutesAgo(n int) time.Time { return morning.Add(-time.Duration(n) * time.Minute) }

func pointer[T any](v T) *T { return &v }

var morning = testkit.Now().Add(8 * time.Hour)

func TestBrokenEntriesAreReportedOnce(t *testing.T) {
	w := newWorld(t, Deps{})
	errs := []contracts.EntryError{
		{Reason: "ENTRY_WITHOUT_ID_OR_URL", EntrySHA256: "a", Entry: record.Record{"title": "zero\x00byte"}},
		{Reason: "ENTRY_WITHOUT_ID_OR_URL", EntrySHA256: "a"},
		{Reason: "INVALID_PUBLISHER_ENTRY", EntrySHA256: "b", Error: "KeyError: 'id'"},
	}
	for range 2 {
		w.in(func(ctx context.Context, tx store.Tx) error {
			return w.EntryErrors(ctx, tx, "S16", "https://ondo.finance/blog", errs, testkit.Now())
		})
	}
	w.in(func(ctx context.Context, tx store.Tx) error {
		return w.EntryErrors(ctx, tx, "S16", "https://ondo.finance/blog", nil, testkit.Now())
	})
	key, content := w.one()
	if !strings.HasPrefix(key, "entry-errors:S16:") || content.Document != nil {
		t.Errorf("got %s %+v", key, content)
	}
	if !strings.Contains(content.Text, "S16 · Ondo Finance") || strings.Count(content.Text, "Запись без идентификатора") != 1 {
		t.Errorf("got\n%s", content.Text)
	}
}

func TestManyBrokenEntriesComeAsAFile(t *testing.T) {
	w := newWorld(t, Deps{})
	var errs []contracts.EntryError
	for i := range 60 {
		errs = append(errs, contracts.EntryError{
			Reason: "INVALID_PUBLISHER_ENTRY", EntrySHA256: strings.Repeat("a", i+1), Error: strings.Repeat("x", 100),
		})
	}
	w.in(func(ctx context.Context, tx store.Tx) error {
		return w.EntryErrors(ctx, tx, "S16", "https://ondo.finance/blog", errs, testkit.Now())
	})
	_, content := w.one()
	if content.Document == nil || content.Filename != "entry-errors.txt" || len(*content.Document) <= len(content.Text) {
		t.Errorf("got %+v", content)
	}
}

func TestLostAlertIsReportedOnce(t *testing.T) {
	w := newWorld(t, Deps{})
	for range 2 {
		w.in(func(ctx context.Context, tx store.Tx) error { return w.DeliveryFailed(ctx, tx, 41, "DEC-1") })
	}
	key, content := w.one()
	if key != "delivery-failed:41" || content.Text != "Delivery failed: DEC-1" {
		t.Errorf("got %s %+v", key, content)
	}
}

func TestDecisionAboutADateIsReportedOnce(t *testing.T) {
	for _, c := range []struct {
		send bool
		text string
	}{
		{false, "TANK OPS · Решение по дате\nИстория: Запуск сети\nДата: Голосование\nРешение: не отправлено\nПричина: Перенесли"},
		{true, "TANK OPS · Решение по дате\nИстория: Запуск сети\nДата: Голосование\nРешение: отправлено\nПричина: Перенесли"},
	} {
		w := newWorld(t, Deps{})
		w.event("EVT-1")
		w.session("S", "EVT-1", nil)
		w.exec(`INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, fired_at, created_at)
			VALUES ('M', 'EVT-1', 'Голосование', now(), 'FIRED', now(), now())`)
		decision := rows.Decision{
			DecisionID: "DEC-1", EventID: "EVT-1", SessionID: "S", NewsKey: "milestone:M", MilestoneID: pointer("M"),
			Send: c.send, Reason: "Перенесли", CreatedAt: testkit.Now(),
		}
		if c.send {
			decision.Text, decision.SourceURL = pointer("t"), pointer("https://a.example")
		}
		w.decision(decision)
		for range 2 {
			w.in(func(ctx context.Context, tx store.Tx) error {
				return w.DateDecided(ctx, tx, decision, "Запуск сети", "Голосование")
			})
		}
		key, content := w.one()
		if key != "date-decided:DEC-1" || content.Text != c.text {
			t.Errorf("got %s\n%s", key, content.Text)
		}
		if n := w.notices()[0]; *n.EventID != "EVT-1" || *n.SessionID != "S" {
			t.Errorf("got %+v", n)
		}
	}
}

func TestInputThatFailedIsReportedOnce(t *testing.T) {
	w := newWorld(t, Deps{})
	w.event("EVT-1")
	w.session("S", "EVT-1", nil)
	w.message("S", "INPUT", "item:I", pointer(1), testkit.Now())
	w.message("S", "INPUT", "milestone:M", pointer(2), testkit.Now())
	w.message("S", "INPUT", "milestone:N", nil, testkit.Now())
	for range 2 {
		w.in(func(ctx context.Context, tx store.Tx) error {
			return w.InputFailed(ctx, tx, "S", contracts.Milestone, "GatewayError")
		})
	}
	key, content := w.one()
	want := "TANK OPS · Агент не обработал сообщение\nСообщение: дата\nИстория: EVT-1\nОшибка: GatewayError"
	if key != "turn-failed:2" || content.Text != want {
		t.Errorf("got %s\n%s", key, content.Text)
	}
	w.message("S", "INPUT", "continue:2", pointer(3), testkit.Now())
	w.in(func(ctx context.Context, tx store.Tx) error {
		return w.InputFailed(ctx, tx, "S", contracts.Continue, "GatewayError")
	})
	if found := w.notices(); len(found) != 2 || found[1].DedupKey != "turn-failed:4" {
		t.Errorf("got %+v", found)
	}
	w.event("EVT-2")
	w.session("EMPTY", "EVT-2", nil)
	err := w.store.InTx(w.ctx, func(ctx context.Context, tx store.Tx) error {
		return w.InputFailed(ctx, tx, "EMPTY", contracts.Milestone, "GatewayError")
	})
	if err == nil || err.Error() != "Agent session EMPTY has no input that could fail" {
		t.Errorf("got %v", err)
	}
}

func (w *world) check(at time.Time) {
	w.t.Helper()
	if err := w.checkStall(w.ctx, at); err != nil {
		w.t.Fatal(err)
	}
}

func TestPort_test_queued_agent_turn_past_threshold_raises_one_alarm_per_stall(t *testing.T) {
	w := newWorld(t, Deps{})
	w.session("S", "", nil)
	w.message("S", "INPUT", "item:1", nil, minutesAgo(31))
	w.message("S", "INPUT", "item:2", nil, minutesAgo(3))
	done := make(chan error)
	for range 4 {
		go func() { done <- w.checkStall(w.ctx, morning) }()
	}
	if err := errors.Join(<-done, <-done, <-done, <-done); err != nil {
		t.Fatal(err)
	}
	w.check(morning.Add(time.Minute))
	key, content := w.one()
	want := "TANK OPS · Агент не разбирает очередь\nЖдут агента: 2; самое старое ждёт 31 мин (с 2026-12-24 07:29 UTC)\n" +
		"Сессий в работе: 0\nВызовов модели агента за 15 мин: 0\nПорог: 30 мин (agent_queue_alarm_min); причина: QUEUE_WAIT"
	if key != "stall:20261224T0800" || content.Text != want || !slices.Equal(content.Reasons, []string{queueWait}) ||
		content.RecoveredAt != nil {
		t.Errorf("got %s %+v", key, content)
	}
}

func TestPort_test_alarm_rearms_after_the_queue_recovers(t *testing.T) {
	w := newWorld(t, Deps{})
	w.session("S", "", nil)
	w.message("S", "INPUT", "item:1", nil, minutesAgo(35))
	w.check(morning)
	w.exec(`UPDATE tank.agent_messages SET seq = 1`)
	w.check(morning.Add(time.Minute))
	_, content := w.one()
	if content.RecoveredAt == nil || !content.RecoveredAt.Equal(morning.Add(time.Minute)) {
		t.Errorf("got %+v", content)
	}
	w.check(morning.Add(2 * time.Minute))
	if _, again := w.one(); !again.RecoveredAt.Equal(*content.RecoveredAt) {
		t.Errorf("the recovery moved to %v", again.RecoveredAt)
	}
	w.message("S", "INPUT", "item:2", nil, morning.Add(20*time.Minute))
	w.check(morning.Add(time.Hour))
	if found := w.notices(); len(found) != 2 || found[1].DedupKey != "stall:20261224T0900" {
		t.Errorf("got %+v", found)
	}
}

func TestPort_test_busy_session_without_agent_model_calls_raises_alarm(t *testing.T) {
	w := newWorld(t, Deps{})
	w.session("S", "", pointer(minutesAgo(40)))
	w.message("S", "ASSISTANT", "", pointer(1), minutesAgo(41))
	w.check(morning)
	if _, content := w.one(); !slices.Equal(content.Reasons, []string{llmSilence}) {
		t.Errorf("got %+v", content)
	}
}

func TestPort_test_working_analyst_and_short_waits_raise_no_alarm(t *testing.T) {
	w := newWorld(t, Deps{})
	w.session("S1", "", pointer(minutesAgo(40)))
	w.session("S2", "", pointer(minutesAgo(2)))
	w.session("S3", "", nil)
	w.message("S1", "ASSISTANT", "", pointer(1), minutesAgo(4))
	w.message("S1", "INPUT", "item:0", nil, minutesAgo(39))
	w.message("S3", "INPUT", "item:1", nil, minutesAgo(29))
	w.check(morning)
	if found := w.notices(); len(found) != 0 {
		t.Errorf("got %+v", found)
	}
}

func TestPort_test_alarm_threshold_comes_from_configuration(t *testing.T) {
	w := newWorld(t, Deps{Gen: generation(t, nil, "agent_stall_alarm_min: 60\nagent_queue_alarm_min: 90\n")})
	w.session("S", "", nil)
	w.message("S", "INPUT", "item:1", nil, minutesAgo(89))
	w.session("BUSY", "", pointer(minutesAgo(59)))
	w.check(morning)
	if found := w.notices(); len(found) != 0 {
		t.Errorf("got %+v", found)
	}
	w.check(morning.Add(time.Minute))
	if _, content := w.one(); !slices.Equal(content.Reasons, []string{queueWait, llmSilence}) {
		t.Errorf("got %+v", content)
	}
}

func (w *world) beat(at time.Time) string {
	w.t.Helper()
	w.exec(`DELETE FROM tank.telegram_messages WHERE kind = 'NOTICE'`)
	if err := w.heartbeat(w.ctx, at); err != nil {
		w.t.Fatal(err)
	}
	key, content := w.one()
	if key != "heartbeat:2026-12-24" {
		w.t.Errorf("got %s", key)
	}
	return content.Text
}

const quiet = "Tank 24h: researched=0; alerts sent=0; not sent=0; longest wait=0m; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; " +
	"filter calls=0, tokens=0/0; " + diskText

func TestHeartbeatIsSentOnceADayFromItsTime(t *testing.T) {
	w := newWorld(t, Deps{})
	if err := w.heartbeat(w.ctx, morning.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if found := w.notices(); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
	done := make(chan error)
	for range 4 {
		go func() { done <- w.heartbeat(w.ctx, morning) }()
	}
	if err := errors.Join(<-done, <-done, <-done, <-done); err != nil {
		t.Fatal(err)
	}
	if _, content := w.one(); content.Text != quiet {
		t.Errorf("got  %s\nwant %s", content.Text, quiet)
	}
	w.exec(`UPDATE tank.telegram_messages SET status = 'FAILED'`)
	for _, at := range []time.Time{morning.Add(15 * time.Hour), morning.Add(24*time.Hour - time.Minute)} {
		if err := w.heartbeat(w.ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.heartbeat(w.ctx, morning.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if found := w.notices(); len(found) != 2 || found[1].DedupKey != "heartbeat:2026-12-25" {
		t.Errorf("got %+v", found)
	}
}

func TestHeartbeatCountsWork(t *testing.T) {
	w := newWorld(t, Deps{Items: running(4)})
	w.event("E")
	w.session("S1", "E", pointer(morning.Add(-time.Minute)))
	w.session("S2", "", nil)
	w.session("S3", "", nil)
	w.news("S1", "item:4", pointer(1), morning.Add(-25*time.Hour))
	w.message("S1", "ASSISTANT", "", pointer(2), morning.Add(-23*time.Hour))
	w.news("S1", "item:3", pointer(3), minutesAgo(100))
	w.message("S1", "ASSISTANT", "", pointer(4), minutesAgo(88))
	w.message("S1", "INPUT", "telegram:1", pointer(5), minutesAgo(80))
	w.message("S1", "ASSISTANT", "", pointer(6), minutesAgo(40))
	w.news("S2", "item:1", nil, morning.Add(-90*time.Second))
	w.news("S3", "item:2", nil, morning.Add(-time.Hour))
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = now() WHERE session_id = 'S3'`)
	w.session("S4", "", nil)
	w.news("S4", "item:5", pointer(1), minutesAgo(300))
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = now() WHERE session_id = 'S4'`)
	w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, next_attempt_at, scoring_calls,
		scoring_tokens_in, scoring_tokens_out, scored_at) VALUES
		('a', 'S16', 'a', now(), 'NEW', $1::timestamptz - interval '61.5 s', 0, 0, 0, NULL),
		('b', 'S16', 'b', now(), 'NEW', $1::timestamptz + interval '1 h', 2, 900, 20, $1::timestamptz - interval '8 h'),
		('c', 'S16', 'c', now(), 'FILTERED_OUT', now(), 1, 100, 5, $1),
		('d', 'S16', 'd', now(), 'DONE', now(), 7, 7000, 70, $1::timestamptz - interval '8 h 1 s')`, morning)
	w.exec(`INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor) VALUES
		('E', 'btc', now(), NULL, now()), ('E', 'eth', now(), $1::timestamptz + interval '1 s', now()),
		('E', 'sol', now(), $1, now())`, morning)
	w.exec(`INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, fired_at, created_at)
		VALUES ('M', 'E', 'm', now(), 'FIRED', now(), now())`)
	for i, d := range []rows.Decision{
		{ItemID: pointer("a"), Send: true, CreatedAt: minutesAgo(10)},
		{ItemID: pointer("b"), Send: true, CreatedAt: minutesAgo(20)},
		{ItemID: pointer("c"), CreatedAt: minutesAgo(30)},
		{MilestoneID: pointer("M"), CreatedAt: minutesAgo(40)},
		{Send: true, CreatedAt: minutesAgo(50)},
		{ItemID: pointer("d"), Send: true, CreatedAt: morning.Add(-25 * time.Hour)},
	} {
		d.DecisionID, d.NewsKey = fmt.Sprintf("D%d", i), fmt.Sprintf("n:%d", i)
		d.EventID, d.SessionID, d.Reason = "E", "S1", "r"
		if d.Send {
			d.Text, d.SourceURL = pointer("t"), pointer("https://a.example")
		}
		w.decision(d)
	}
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, decision_id, status,
		created_at, sent_at, next_attempt_at)
		SELECT 'OUT', 'ALERT', 'alert:D' || v, 1, v + 1, 'E', 'D' || v, 'SENT', now(),
			$1::timestamptz - make_interval(hours => (v + 1) * 10), now()
		FROM generate_series(0, 1) v
		UNION ALL SELECT 'OUT', 'ALERT', 'alert:D5', 1, 9, 'E', 'D5', 'SENT', now(), $1::timestamptz - interval '25 h', now()
		UNION ALL SELECT 'OUT', 'ALERT', 'alert:D4', 1, NULL, 'E', 'D4', 'FAILED', now(), NULL, now()`, morning)
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, item_id, status, error, created_at, next_attempt_at)
		VALUES ('OUT', 'ITEM', 'item:a', 1, 'a', 'PENDING', 'HTTP 503', now(), $1::timestamptz + interval '5 min'),
			('OUT', 'ITEM', 'item:b', 1, 'b', 'FAILED', 'HTTP 400', now(), $1::timestamptz - interval '5 h'),
			('OUT', 'ITEM', 'item:c', 1, 'c', 'PENDING', NULL, now(), $1::timestamptz + interval '5 min')`, morning)
	w.exec(`INSERT INTO tank.feeds (source_id, feed, cursor, recent_reads) VALUES
		('S16', 'https://ondo.finance/blog', '{}', '{t,f,t,t,t,t,t,t,t,t}'), ('S99', 'gone', '{}', '{f}')`)
	want := "Tank 24h: researched=4; alerts sent=2; not sent=2; longest wait=12m; hot tokens=2; queue lag=90s; analysis backlog queued=3, running=5; " +
		"filter calls=3, tokens=1000/25; " + diskText +
		"; Ops: не удалось доставить или обновить 2 карточек; failing source feeds: S16:0 1/10"
	if got := w.beat(morning); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestPort_test_heartbeat_lag_ignores_work_scheduled_for_later(t *testing.T) {
	w := newWorld(t, Deps{})
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at, next_attempt_at)
		VALUES ('OUT', 'FILE', 'file:1', 1, '{}', 'PENDING', now(), $1::timestamptz + interval '5 min')`, morning)
	if got := w.beat(morning); got != quiet {
		t.Errorf("got %s", got)
	}
}

func TestOverdueCleanupIsReported(t *testing.T) {
	w := newWorld(t, Deps{})
	w.event("E")
	day := func(days int) time.Time { return morning.AddDate(0, 0, -days) }
	const clean = `TRUNCATE tank.token_analyses, tank.supply_obs, tank.capture_targets, tank.agent_messages, tank.agent_sessions CASCADE`
	for name, c := range map[string]struct {
		sql           string
		kept, overdue time.Time
	}{
		"analysis": {`INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build)
			VALUES ('A', 'E', 't', now(), $1, '{}', 'b')`, day(91), day(93)},
		"inventory": {`INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('t', 'EXCHANGE_INVENTORY', $1, '{}')`,
			day(91), day(93)},
		"flows": {`INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('t', 'WALLET_FLOWS', $1, '{}')`, day(8), day(10)},
		"target": {`INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor)
			VALUES ('E', 't', now(), $1, now())`, day(91), day(93)},
		"conversation": {`WITH s AS (INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at,
			sheet_revisions, model, prompt_version) VALUES ('S', 'E', 'CLOSED', now(), now(), $1, '{}', 'm', 'p') RETURNING session_id)
			INSERT INTO tank.agent_messages (session_id, seq, kind, content) SELECT session_id, 1, 'ASSISTANT', '{}' FROM s`,
			day(91), day(93)},
	} {
		for at, want := range map[time.Time]string{c.kept: quiet, c.overdue: quiet + "; PostgreSQL cleanup overdue"} {
			w.exec(clean)
			w.exec(c.sql, at)
			if got := w.beat(morning); got != want {
				t.Errorf("%s at %s: got %s", name, at, got)
			}
		}
	}
}

func TestSlowCleanupCheckDoesNotHoldTheHeartbeat(t *testing.T) {
	w := newWorld(t, Deps{})
	if w.checkTimeout != 10*time.Second {
		t.Errorf("got %v", w.checkTimeout)
	}
	w.checkTimeout = 100 * time.Millisecond
	w.exec(`BEGIN`)
	w.exec(`LOCK TABLE tank.token_analyses IN ACCESS EXCLUSIVE MODE`)
	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	err := w.heartbeat(ctx, morning)
	w.exec(`ROLLBACK`)
	if err != nil {
		t.Fatal(err)
	}
	if _, content := w.one(); content.Text != quiet+"; PostgreSQL cleanup check failed" {
		t.Errorf("got %s", content.Text)
	}
}

func TestPort_test_a_stale_list_of_kept_days_is_reported_as_stopped_deletion(t *testing.T) {
	market := testkit.ClickHouse(t)
	w := newWorld(t, Deps{ClickHouse: market})
	exec := func(sql string) {
		t.Helper()
		if err := market.Exec(w.ctx, sql, nil); err != nil {
			t.Fatal(err)
		}
	}
	const stopped = "; ClickHouse deletion stopped, list of kept days last refreshed: "
	if got := w.beat(morning); got != quiet {
		t.Errorf("another database must not be checked: %s", got)
	}
	w.checkDeletes = true
	if got := w.beat(morning); got != quiet+"; ClickHouse deletion check failed" {
		t.Errorf("without the table: %s", got)
	}
	exec(`CREATE TABLE mkt.preserved_days (day Date, checked_at DateTime('UTC')) ENGINE = ReplacingMergeTree(checked_at) ORDER BY day`)
	if got := w.beat(morning); got != quiet+stopped+"never" {
		t.Errorf("an empty list: %s", got)
	}
	exec(`INSERT INTO mkt.preserved_days VALUES ('1970-01-01', '2026-01-02 03:04:05')`)
	if got := w.beat(morning); got != quiet+stopped+"2026-01-02 03:04:05 UTC" {
		t.Errorf("a stale list: %s", got)
	}
	exec(`INSERT INTO mkt.preserved_days SELECT '2026-01-01', now('UTC') - 1800`)
	if got := w.beat(morning); got != quiet {
		t.Errorf("a fresh list: %s", got)
	}
}

func TestPort_test_a_failed_clickhouse_check_is_reported_and_the_heartbeat_is_still_sent(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"hang": func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			market, err := clickhouse.New(testkit.Server(t, handler).URL, nil, nil, productionMarket)
			if err != nil {
				t.Fatal(err)
			}
			defer market.Close()
			w := newWorld(t, Deps{ClickHouse: market})
			if !w.checkDeletes || w.checkTimeout != 10*time.Second {
				t.Errorf("got %v, %v", w.checkDeletes, w.checkTimeout)
			}
			w.checkTimeout = 100 * time.Millisecond
			if got := w.beat(morning); got != quiet+"; ClickHouse deletion check failed" {
				t.Errorf("got %s", got)
			}
		})
	}
}
