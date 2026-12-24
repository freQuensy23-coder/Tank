//go:build integration

package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/telegram"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
)

const (
	patience       = 20 * time.Second
	botID    int64 = 7
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t testing.TB, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

type quickClock struct {
	*clock.Fake
	mu     sync.Mutex
	waited []time.Duration
}

func (c *quickClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.waited = append(c.waited, d)
	c.mu.Unlock()
	return clock.System{}.Sleep(ctx, 5*time.Millisecond)
}

func (c *quickClock) slept(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, waited := range c.waited {
		if waited == d {
			return true
		}
	}
	return false
}

type lockedBuffer struct {
	mu      sync.Mutex
	written bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.written.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.written.String()
}

type object = map[string]any

type world struct {
	t        *testing.T
	env      *testkit.Env
	clock    *quickClock
	logs     *lockedBuffer
	client   contracts.TelegramClient
	outbox   *outbox.Outbox
	inbox    *Service
	sessions *session.Service
	sheets   *tokensheet.Service
	handler  *Handler
	receiver *Receiver

	mu      sync.Mutex
	calls   []string
	replies map[string]func(body object) (int, string)
	updates []object
	files   map[string]string
	turn    func(ctx context.Context, turn contracts.Turn) (string, error)
	opened  []contracts.SessionFiles
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		t: t, env: testkit.NewEnv(t), logs: &lockedBuffer{}, files: map[string]string{},
		replies: map[string]func(object) (int, string){},
		turn:    func(context.Context, contracts.Turn) (string, error) { return "**Ответ**", nil },
	}
	w.clock = &quickClock{Fake: w.env.Clock}
	settings := w.env.Gen.Settings()
	settings.TelegramToken = "7:fake"
	gen, err := config.Resolve(settings)
	must(t, err)
	log := slog.New(redact.NewHandler(w.logs, redact.NewSet(), slog.LevelInfo))
	w.client, err = telegram.New(telegram.Deps{Gen: gen, Transport: testkit.Transport(t, http.HandlerFunc(w.serve))})
	must(t, err)
	w.outbox, err = outbox.New(outbox.Deps{Store: w.env.Store, Clock: w.clock})
	must(t, err)
	w.inbox, err = New(Deps{
		Store: w.env.Store, Gen: gen, Clock: w.clock, Log: log, Outbox: w.outbox, Client: w.client,
		AlertsChat: alertsChat, OpsChat: opsChat,
	})
	must(t, err)
	w.sheets, err = tokensheet.New(tokensheet.Deps{
		Store: w.env.Store, Gen: gen, Clock: w.clock, Outbox: w.outbox, OpsChat: opsChat,
	})
	must(t, err)
	w.sessions, err = session.New(session.Deps{
		Store: w.env.Store, Gen: gen, Clock: w.clock, IDs: w.env.IDs, Log: log, Prompts: prompts{w}, TurnRunner: runner{w},
		Sandbox: sandbox{w}, TokenSheets: w.sheets, Answers: w.inbox, Files: w.inbox, OpsCards: opsCards{}, Notices: notices{},
	})
	must(t, err)
	w.handler, err = NewHandler(HandlerDeps{Inbox: w.inbox, Sessions: w.sessions})
	must(t, err)
	w.receiver, err = NewReceiver(ReceiverDeps{Inbox: w.inbox, TokenSheets: w.sheets, Stored: w.handler.Wake})
	must(t, err)
	w.seed()
	return w
}

func (w *world) seed() {
	w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class)
SELECT 'E' || n, 'x', 'OPEN', 'LIVE', false, 'LOW', now(), now(), 'LOW' FROM generate_series(1, 3) n`)
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at, sheet_revisions, model, prompt_version)
SELECT 'S' || n, 'E' || n, 'OPEN', $1, $1, NULL, '{}', 'm', 'p' FROM generate_series(1, 2) n`, testkit.Now())
	w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
SELECT 'I' || n, 'S14', n::text, now(), 'NEW' FROM generate_series(1, 9) n`)
}

type prompts struct{ w *world }

func (prompts) Build(context.Context) (contracts.PromptBundle, error) {
	return contracts.PromptBundle{System: "system", Version: "p"}, nil
}

func (p prompts) Message(
	ctx context.Context, _ store.Querier, _ rows.Session, _ contracts.InputKind, payload json.RawMessage,
) (string, error) {
	var question rows.QuestionPayload
	if err := json.Unmarshal(payload, &question); err != nil {
		return "", err
	}
	return p.w.inbox.Message(ctx, question.QuestionID)
}

type runner struct{ w *world }

func (r runner) Run(ctx context.Context, turn contracts.Turn) (string, error) {
	r.w.mu.Lock()
	run := r.w.turn
	r.w.mu.Unlock()
	return run(ctx, turn)
}

type box struct{ contracts.Box }

func (box) Replaced() bool                     { return false }
func (box) Spec() string                       { return "spec" }
func (box) CloseBrowser(context.Context) error { return nil }

type sandbox struct{ w *world }

func (sandbox) Ready(context.Context) error { return nil }
func (s sandbox) Open(_ context.Context, _ string, files contracts.SessionFiles) (contracts.Box, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.w.opened = append(s.w.opened, files)
	return box{}, nil
}
func (sandbox) Remove(context.Context, string) error { return nil }
func (sandbox) Sweep(context.Context, func(context.Context, string) (bool, error)) error {
	return nil
}
func (sandbox) Builtins() []contracts.BuiltinTool { return nil }
func (sandbox) Close(context.Context) error       { return nil }

type opsCards struct{ contracts.OpsCards }

func (opsCards) Items(context.Context, store.Tx, ...string) error { return nil }
func (opsCards) Session(context.Context, store.Tx, string) error  { return nil }
func (opsCards) Event(context.Context, store.Tx, string) error    { return nil }

type notices struct{ contracts.Notices }

func (notices) InputFailed(context.Context, store.Tx, string, contracts.InputKind, string) error {
	return nil
}

func (w *world) serve(out http.ResponseWriter, req *http.Request) {
	method := path.Base(req.URL.Path)
	if req.Method == http.MethodGet {
		w.mu.Lock()
		content, found := w.files[method]
		w.calls = append(w.calls, "download "+method)
		w.mu.Unlock()
		if !found {
			out.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(out, content)
		return
	}
	body := object{}
	if strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(req.Body).Decode(&body)
	} else if req.ParseMultipartForm(1<<20) == nil {
		for name, values := range req.MultipartForm.Value {
			body[name] = values[0]
		}
	}
	w.mu.Lock()
	w.calls = append(w.calls, method)
	number := len(w.calls)
	reply := w.replies[method]
	w.mu.Unlock()
	status, text := http.StatusOK, `{"ok":true,"result":true}`
	switch {
	case reply != nil:
		status, text = reply(body)
	case method == "getUpdates":
		text = w.nextUpdates(req.Context(), int64(body["offset"].(float64)))
	case method == "getFile":
		text = fmt.Sprintf(`{"ok":true,"result":{"file_id":"x","file_path":"documents/%s"}}`, body["file_id"])
	case strings.HasPrefix(method, "send") && method != "sendChatAction":
		text = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, 5000+number)
	}
	out.WriteHeader(status)
	_, _ = io.WriteString(out, text)
}

func (w *world) nextUpdates(ctx context.Context, offset int64) string {
	for ctx.Err() == nil {
		var due []object
		w.mu.Lock()
		for _, update := range w.updates {
			if int64(update["update_id"].(int)) >= offset {
				due = append(due, update)
			}
		}
		w.mu.Unlock()
		if len(due) > 0 {
			raw, _ := json.Marshal(due)
			return `{"ok":true,"result":` + string(raw) + `}`
		}
		_ = clock.System{}.Sleep(ctx, 5*time.Millisecond)
	}
	return `{"ok":true,"result":[]}`
}

func (w *world) on(method string, reply func(body object) (int, string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.replies[method] = reply
}

func refusing(status int) func(object) (int, string) {
	return func(object) (int, string) {
		return status, fmt.Sprintf(`{"ok":false,"error_code":%d,"description":"secret text"}`, status)
	}
}

func (w *world) called(method string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, call := range w.calls {
		if call == method {
			n++
		}
	}
	return n
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.env.Store.Exec(w.ctx(), sql, args...)
	must(w.t, err)
}

func (w *world) list(sql string, args ...any) string {
	w.t.Helper()
	named := pgx.NamedArgs{}
	for i, arg := range args {
		named["p"+strconv.Itoa(i+1)] = arg
	}
	found, err := store.Collect[string](w.ctx(), w.env.Store, sql, named)
	must(w.t, err)
	return strings.Join(found, " | ")
}

func (w *world) tx(fn func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	must(w.t, w.env.Store.InTx(w.ctx(), fn))
}

func (w *world) insert(sql string, args ...any) (id int64) {
	w.t.Helper()
	must(w.t, w.env.Store.Pool().QueryRow(w.ctx(), sql, args...).Scan(&id))
	return id
}

func (w *world) sent(kind rows.TelegramKind, chat, message int64, event, item, session *string, content any) int64 {
	w.t.Helper()
	raw, err := json.Marshal(content)
	must(w.t, err)
	return w.insert(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, item_id,
  session_id, content, status, created_at, sent_at)
VALUES ('OUT', $1, 'test:' || $3::bigint, $2, $3, $4, $5, $6, $7, 'SENT', now(), now()) RETURNING id`,
		string(kind), chat, message, event, item, session, json.RawMessage(raw))
}

func ptr(text string) *string { return &text }

func (w *world) card(event string, version int32, message int64, session *string, body string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at, session_id)
VALUES ($1, $2, 'FULL', 'MAJOR', '{}', $3, '{}', '{}', false, 'b', now(), $4)`, event, version, json.RawMessage(body), session)
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, created_at, sent_at)
VALUES ('OUT', 'CARD', 'card:' || $1::text || ':' || $2::int, $3, $4, $1, $2, 'SENT', now(), now())`, event, version, alertsChat, message)
}

func (w *world) opsCard(item string, message int64) {
	w.t.Helper()
	w.sent(rows.TelegramItem, opsChat, message, nil, &item, nil, object{})
}

func (w *world) given(item, session, key string, read bool) {
	w.t.Helper()
	w.exec(`UPDATE tank.items SET status = 'WITH_AGENT', session_id = $2 WHERE item_id = $1`, item, session)
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content)
VALUES ($1, CASE WHEN $3 THEN (SELECT coalesce(max(seq), 0) + 1 FROM tank.agent_messages WHERE session_id = $1) END, 'INPUT', $2, '{}')`,
		session, key, read)
}

func (w *world) end(session, status string) {
	w.t.Helper()
	w.exec(`UPDATE tank.agent_sessions SET status = $2, closed_at = now() WHERE session_id = $1`, session, status)
}

func message(chat, id, replyTo int64, extra object) object {
	made := object{"message_id": id, "date": 1, "chat": object{"id": chat}, "from": object{"id": 9}}
	if replyTo != 0 {
		made["reply_to_message"] = object{"message_id": replyTo, "from": object{"id": botID}, "text": "  Показанный\nтекст "}
	}
	for name, value := range extra {
		made[name] = value
	}
	return made
}

func (w *world) receive(m object) string {
	w.t.Helper()
	raw, err := json.Marshal(m)
	must(w.t, err)
	must(w.t, w.receiver.receive(w.ctx(), contracts.RawUpdate{ID: 1, Message: raw}))
	return w.list(`SELECT id::text FROM tank.telegram_messages WHERE direction = 'IN' AND chat_id = @p1 AND message_id = @p2`,
		m["chat"].(object)["id"], m["message_id"])
}

func (w *world) run(run func(ctx context.Context) error) (stop func()) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(w.ctx())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = run(ctx)
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	w.t.Cleanup(stop)
	return stop
}

func (w *world) handle() {
	w.t.Helper()
	w.handler.Wake()
	defer w.run(w.handler.Run)()
	testkit.Eventually(w.t, patience, w.handler.Idle)
}

func (w *world) state(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', status, coalesce(session_id, '-'), coalesce(event_id, '-'), coalesce(item_id, '-'),
  coalesce(error, '-'), attempts) FROM tank.telegram_messages WHERE id = @p1::text::bigint`, id)
}

func (w *world) answers(id string) string {
	w.t.Helper()
	return w.list(`SELECT content->>'text' FROM tank.telegram_messages
WHERE kind = 'ANSWER' AND dedup_key LIKE 'answer:' || @p1::text || ':%' ORDER BY id`, id)
}

func (w *world) inputs() string {
	w.t.Helper()
	return w.list(`SELECT session_id || ' ' || dedup_key FROM tank.agent_messages WHERE dedup_key LIKE 'telegram:%' ORDER BY id`)
}

func number64(t testing.TB, text string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(text, 10, 64)
	must(t, err)
	return n
}

func (w *world) waitForLock() {
	w.t.Helper()
	testkit.Eventually(w.t, patience, func() bool {
		return w.list(`SELECT 'yes' FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' LIMIT 1`) != ""
	})
}
