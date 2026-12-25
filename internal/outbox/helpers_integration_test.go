//go:build integration

package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const patience = time.Minute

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

func (c *quickClock) longWaits() (long []time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, d := range c.waited {
		if d != pollEvery {
			long = append(long, d)
		}
	}
	return long
}

type call struct {
	method string
	body   map[string]any
}

func (c call) text() string {
	for _, name := range []string{"text", "caption"} {
		if text, ok := c.body[name].(string); ok {
			return text
		}
	}
	return ""
}

type world struct {
	t     *testing.T
	store *store.Store
	clock *quickClock
	box   *Outbox
	lost  chan struct{}
	logs  *lockedBuffer
	*Sender

	mu     sync.Mutex
	calls  []call
	reply  func(c call, n int) (status int, body string)
	onSent func(ctx context.Context, tx store.Tx, eventID string) error
	html   string
	broken error
	posted []string
	asked  int
}

type sessions struct {
	contracts.Sessions
	w *world
}

func (s sessions) Post(_ context.Context, tx store.Tx, in contracts.Input) (contracts.Posted, error) {
	s.w.mu.Lock()
	s.w.asked++
	s.w.mu.Unlock()
	tx.AfterCommit(func(context.Context) {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		s.w.posted = append(s.w.posted, fmt.Sprintf("%s %s %s %d %s", in.To.EventID, in.Kind, in.Key, in.Priority, in.Payload))
	})
	return contracts.Posted{SessionID: "S1"}, nil
}

func (w *world) posts() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.posted)
}

var errRefused = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

type cards struct {
	contracts.OpsCards
	w *world
}

func (c cards) Event(ctx context.Context, tx store.Tx, eventID string) error {
	if _, err := tx.Exec(ctx, `UPDATE tank.events SET entities = entities || '[{}]' WHERE event_id = $1`, eventID); err != nil {
		return err
	}
	c.w.mu.Lock()
	hook := c.w.onSent
	c.w.mu.Unlock()
	if hook != nil {
		return hook(ctx, tx, eventID)
	}
	return nil
}

func (c cards) Render(context.Context, store.Querier, string, time.Time) (string, error) {
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	return c.w.html, nil
}

type notices struct {
	contracts.Notices
	w *world
}

func (n notices) DeliveryFailed(ctx context.Context, tx store.Tx, id int64, eventID string, version int32) error {
	_, _, err := n.w.box.Enqueue(ctx, tx, contracts.OutMessage{
		Kind: rows.TelegramNotice, Key: rows.TelegramKeyDeliveryFailed(id), ChatID: opsChat,
		Content: rows.NoticeContent{Text: fmt.Sprintf("Delivery failed: %s:%d", eventID, version)},
	})
	return err
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		t: t, store: testkit.Postgres(t), clock: &quickClock{Fake: testkit.Clock()}, logs: &lockedBuffer{}, html: "<b>1</b>",
	}
	w.execute(`INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, entities, known_at, last_news_at)
SELECT 'E' || n, 'x', 'OPEN', 'LIVE', false, 'LOW', '[]', now(), now() FROM generate_series(1, 2) n`)
	w.execute(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('S1', 'E1', 'OPEN', now(), now(), '{}', 'm', 'p')`)
	w.execute(`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
SELECT 'I' || n, 'S14', n::text, now(), 'NEW' FROM generate_series(1, 3) n`)
	var err error
	w.box, err = New(Deps{Store: w.store, Clock: w.clock})
	must(t, err)
	w.restart(nil)
	return w
}

func (w *world) restart(wrap func(contracts.TelegramClient) contracts.TelegramClient) {
	w.t.Helper()
	server := testkit.Transport(w.t, http.HandlerFunc(w.serve))
	client := telegramOver(w.t, testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		w.mu.Lock()
		broken := w.broken
		w.mu.Unlock()
		if errors.Is(broken, errRefused) {
			return nil, broken
		}
		res, err := server.RoundTrip(req)
		if err == nil && broken != nil {
			_ = res.Body.Close()
			return nil, broken
		}
		return res, err
	}))
	if wrap != nil {
		client = wrap(client)
	}
	w.lost = make(chan struct{})
	sender, err := NewSender(SenderDeps{
		Store: w.store, Gen: generation(w.t), Clock: w.clock, Lost: w.lost,
		Log:    slog.New(redact.NewHandler(w.logs, redact.NewSet(), slog.LevelInfo)),
		Outbox: w.box, Client: client, OpsCards: cards{w: w}, Notices: notices{w: w}, TokenSheets: joinedPreview{},
		Sessions: sessions{w: w},
	})
	must(w.t, err)
	w.Sender = sender
}

func (w *world) serve(out http.ResponseWriter, req *http.Request) {
	seen := seenRequest(w.t, req)
	body, _ := seen["body"].(map[string]any)
	made := call{method: path.Base(req.URL.Path), body: body}
	w.mu.Lock()
	w.calls = append(w.calls, made)
	n, reply := len(w.calls), w.reply
	w.mu.Unlock()
	status, text := 0, ""
	if reply != nil {
		status, text = reply(made, n)
	}
	if status < 0 {
		panic(http.ErrAbortHandler)
	}
	if status == 0 {
		status, text = http.StatusOK, fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, 500+n)
	}
	out.WriteHeader(status)
	_, _ = io.WriteString(out, text)
}

func (w *world) answers(reply func(c call, n int) (int, string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reply = reply
}

func (w *world) whenTouched(hook func(ctx context.Context, tx store.Tx, eventID string) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onSent = hook
}

func (w *world) shows(html string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.html = html
}

func (w *world) requests() []call {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

func (w *world) texts() (texts []string) {
	for _, c := range w.requests() {
		texts = append(texts, c.text())
	}
	return texts
}

func (w *world) run() (stop func() error) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(testkit.Context(w.t))
	done := make(chan error, 1)
	sender := w.Sender
	go func() { done <- sender.Run(ctx) }()
	stop = sync.OnceValue(func() error {
		cancel()
		return <-done
	})
	w.t.Cleanup(func() { _ = stop() })
	w.eventually(func() bool {
		sender.lanes[1].pause.Lock()
		defer sender.lanes[1].pause.Unlock()
		return sender.lanes[1].free > 0
	})
	return stop
}

func (w *world) eventually(ok func() bool) {
	w.t.Helper()
	testkit.Eventually(w.t, patience, ok)
}

func (c *quickClock) polls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waited)
}

func (w *world) quiet() {
	w.t.Helper()
	before := w.clock.polls()
	w.eventually(func() bool { return w.clock.polls() >= before+9 })
	w.eventually(func() bool {
		return !slices.ContainsFunc(w.lanes, func(l *lane) bool { return !l.loop.Idle() })
	})
}

func (w *world) rest(d time.Duration) {
	w.t.Helper()
	w.clock.Advance(d)
	w.Wake()
	w.quiet()
}

func (w *world) execute(sql string, args ...any) {
	w.t.Helper()
	_, err := w.store.Exec(testkit.Context(w.t), sql, args...)
	must(w.t, err)
}

func (w *world) query(sql string) string {
	w.t.Helper()
	found, err := store.Collect[string](testkit.Context(w.t), w.store, sql, pgx.NamedArgs{})
	must(w.t, err)
	return strings.Join(found, " ")
}

func (w *world) inTx(fn func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	must(w.t, w.store.InTx(testkit.Context(w.t), fn))
}

func (w *world) queue(m contracts.OutMessage) (id int64) {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		made, inserted, err := w.box.Enqueue(ctx, tx, m)
		if err == nil && !inserted {
			return errors.New("not queued")
		}
		id = made
		return err
	})
	return id
}

type cardSpec struct {
	event     string
	version   int32
	kind      rows.CardKind
	immediate bool
	evidence  string
	after     time.Duration
	linked    bool
}

func (w *world) publish(c cardSpec) (id int64) {
	w.t.Helper()
	if c.event == "" {
		c.event = "E1"
	}
	if c.evidence == "" {
		c.evidence = "{}"
	}
	card := rows.CardBody{Text: fmt.Sprintf("%s v%d", c.kind, c.version)}
	if c.linked {
		card.Text += "\na.test · 14:30 UTC"
		card.Source = &rows.CardLink{Text: "a.test", URL: "https://a.test/1"}
	}
	body, err := json.Marshal(card)
	must(w.t, err)
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ($1, $2, $3, 'MAJOR', '{}', $4, '{}', $5, $6, 'b', $7)`, c.event, c.version, string(c.kind), body, json.RawMessage(c.evidence), c.immediate, w.clock.Now()); err != nil {
			return err
		}
		message := contracts.OutMessage{
			Kind: rows.TelegramCard, Key: rows.TelegramKeyCard(c.event, c.version), ChatID: alertsChat, EventID: c.event,
			CardVersion: c.version,
		}
		if c.after > 0 {
			message.NotBefore = w.clock.Now().Add(c.after)
		}
		var err error
		if id, _, err = w.box.Enqueue(ctx, tx, message); err != nil {
			return err
		}
		return w.box.SupersedeCards(ctx, tx, c.event, c.version)
	})
	return id
}

func (w *world) row(id int64) rows.TelegramMessage {
	w.t.Helper()
	row, err := telegramdb.Get(testkit.Context(w.t), w.store, id)
	must(w.t, err)
	if row == nil {
		w.t.Fatalf("no row %d", id)
	}
	return *row
}

func (w *world) status(id int64) string {
	w.t.Helper()
	row := w.row(id)
	text := fmt.Sprintf("%s/%d", row.Status, row.Attempts)
	if row.Error != nil {
		text += "/" + *row.Error
	}
	return text
}

func (w *world) until(id int64, status string) {
	w.t.Helper()
	got := ""
	defer func() {
		if got != status {
			w.t.Logf("row %d is %s, want %s; requests %v", id, got, status, w.texts())
		}
	}()
	w.eventually(func() bool { got = w.status(id); return got == status })
}

func (w *world) milestones(ids ...string) (evidence string) {
	w.t.Helper()
	due := w.clock.Now()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		for _, id := range ids {
			if err := eventsdb.AddWatch(ctx, tx, rows.Watch{
				WatchID: id, EventID: "E1", Kind: "MILESTONE", Origin: "ANALYST", Text: id, DueAt: &due,
				ExpiresAt: due.Add(time.Hour), Status: "CONFIRMED", FiredAt: &due, CreatedAt: due,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return told(ids...)
}

func told(watchIDs ...string) (evidence string) {
	raw, _ := json.Marshal(map[string]any{"milestone_watch_ids": watchIDs})
	return string(raw)
}

func (w *world) consumed() string {
	w.t.Helper()
	return w.query(`SELECT watch_id FROM tank.watches WHERE consumed_at IS NOT NULL ORDER BY watch_id`)
}

func (w *world) touches(event string) string {
	w.t.Helper()
	return w.query(`SELECT jsonb_array_length(entities)::text FROM tank.events WHERE event_id = '` + event + `'`)
}

func refuse(status int) (int, string) { return status, `{"ok":false,"description":"secret text"}` }
