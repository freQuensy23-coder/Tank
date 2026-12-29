//go:build integration

package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	patience = 20 * time.Second

	keyBySeq = `CASE WHEN agent_messages.dedup_key ~ '^research:[^:]+:[0-9]+$' THEN regexp_replace(agent_messages.dedup_key, '[0-9]+$',
  (SELECT ended.seq::text FROM tank.agent_messages ended WHERE ended.id = substring(agent_messages.dedup_key FROM '[0-9]+$')::bigint))
  ELSE agent_messages.dedup_key END`
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want any) {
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
	if d != pollEvery {
		c.waited = append(c.waited, d)
	}
	c.mu.Unlock()
	return clock.System{}.Sleep(ctx, 5*time.Millisecond)
}

func (c *quickClock) waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waited)
}

type world struct {
	t     *testing.T
	env   *testkit.Env
	clock *quickClock
	lost  chan struct{}

	mu       sync.Mutex
	run      func(ctx context.Context, turn contracts.Turn) (string, error)
	open     func(sessionID string, files contracts.SessionFiles) error
	build    func() error
	ready    error
	replaced bool
	turns    []contracts.Turn
	answers  []string
	findings []string
	cards    []string
	items    []string
	notices  []string
	removed  []string
	browsers int
	folders  []string
	opened   []contracts.SessionFiles
}

func newWorld(t *testing.T) *world {
	env := testkit.NewEnv(t)
	return &world{
		t: t, env: env, clock: &quickClock{Fake: env.Clock}, lost: make(chan struct{}),
		run: func(context.Context, contracts.Turn) (string, error) { return "answer", nil },
	}
}

func (w *world) service() *Service {
	w.t.Helper()
	return w.serviceWith(func(settings *config.Settings) { settings.TokenContextEnabled = true })
}

func (w *world) serviceWith(change func(settings *config.Settings)) *Service {
	w.t.Helper()
	settings := w.env.Gen.Settings()
	change(&settings)
	gen, err := config.Resolve(settings)
	must(w.t, err)
	s, err := New(Deps{
		Store: w.env.Store, Gen: gen, Clock: w.clock, IDs: w.env.IDs, Log: slog.New(slog.DiscardHandler), Lost: w.lost,
		Prompts: prompts{w}, TurnRunner: runner{w}, Sandbox: sandbox{w}, TokenSheets: sheets{}, Answers: answers{w},
		OpsCards: cards{w}, Notices: notices{w},
	})
	must(w.t, err)
	return s
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

type prompts struct{ w *world }

func (p prompts) Build(context.Context) (contracts.PromptBundle, error) {
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
	if p.w.build != nil {
		return contracts.PromptBundle{}, p.w.build()
	}
	return contracts.PromptBundle{System: "system", Version: "prompt-2"}, nil
}

func (p prompts) Message(
	_ context.Context, _ store.Querier, session rows.Session, kind contracts.InputKind, payload json.RawMessage,
) (string, error) {
	text := string(kind) + " " + string(payload)
	if !contracts.Background(kind) {
		return text, nil
	}
	if session.TurnStartedAt == nil {
		return "", fault.Runtime("A background message was asked for outside a turn")
	}
	return text + " started " + timeprec.ISO(*session.TurnStartedAt), nil
}

type runner struct{ w *world }

func (r runner) Run(ctx context.Context, turn contracts.Turn) (string, error) {
	r.w.mu.Lock()
	r.w.turns = append(r.w.turns, turn)
	run := r.w.run
	r.w.mu.Unlock()
	return run(ctx, turn)
}

type box struct {
	contracts.Box
	w        *world
	replaced bool
}

func (b box) Replaced() bool { return b.replaced }
func (b box) Spec() string   { return "spec-2" }
func (b box) CloseBrowser(context.Context) error {
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	b.w.browsers++
	return nil
}

type sandbox struct{ w *world }

func (s sandbox) Ready(context.Context) error {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	return s.w.ready
}

func (s sandbox) Open(_ context.Context, sessionID string, files contracts.SessionFiles) (contracts.Box, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.w.opened = append(s.w.opened, files)
	if s.w.open != nil {
		if err := s.w.open(sessionID, files); err != nil {
			return nil, err
		}
	}
	return box{w: s.w, replaced: s.w.replaced}, nil
}

func (s sandbox) Remove(_ context.Context, sessionID string) error {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.w.removed = append(s.w.removed, sessionID)
	return nil
}

func (s sandbox) Sweep(ctx context.Context, keep func(ctx context.Context, sessionID string) (bool, error)) error {
	s.w.mu.Lock()
	folders := slices.Clone(s.w.folders)
	s.w.mu.Unlock()
	for _, folder := range folders {
		wanted, err := keep(ctx, folder)
		if err != nil {
			return err
		}
		if !wanted {
			must(s.w.t, s.Remove(ctx, "swept "+folder))
		}
	}
	return nil
}

func (s sandbox) Builtins() []contracts.BuiltinTool { return nil }
func (s sandbox) Close(context.Context) error       { return nil }

type sheets struct{ contracts.TokenSheets }

func (sheets) Revisions(context.Context, store.Querier) (map[string]int32, error) {
	return map[string]int32{"T": 3}, nil
}

func (sheets) Files(_ context.Context, _ store.Querier, revisions map[string]int32) (map[string]string, error) {
	return map[string]string{"T": "revision " + strconv.Itoa(int(revisions["T"]))}, nil
}

type answers struct{ w *world }

func (a answers) Record(_ context.Context, tx store.Tx, question int64, text string, ok bool) error {
	tx.AfterCommit(func(context.Context) {
		a.w.mu.Lock()
		defer a.w.mu.Unlock()
		a.w.answers = append(a.w.answers, fmt.Sprintf("%d %v %s", question, ok, text))
	})
	return nil
}

func (a answers) Message(_ context.Context, question int64) (string, error) {
	return "question " + strconv.FormatInt(question, 10), nil
}

func (a answers) Attachments(_ context.Context, question int64) ([]contracts.Attachment, error) {
	return []contracts.Attachment{{Filename: strconv.FormatInt(question, 10)}}, nil
}

func (a answers) Finding(_ context.Context, _ store.Tx, call contracts.ToolCall, text string) (int, error) {
	a.w.mu.Lock()
	defer a.w.mu.Unlock()
	a.w.findings = append(a.w.findings, call.EventID+" "+text)
	return 1, nil
}

func (a answers) Report(_ context.Context, _ store.Tx, call contracts.ToolCall, report record.Record) (int, error) {
	a.w.mu.Lock()
	defer a.w.mu.Unlock()
	a.w.findings = append(a.w.findings, call.EventID+" report "+record.Str(report, "verdict"))
	return 2, nil
}

type cards struct{ w *world }

func (c cards) Items(_ context.Context, tx store.Tx, ids ...string) error {
	tx.AfterCommit(func(context.Context) {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.items = append(c.w.items, ids...)
	})
	return nil
}

func (c cards) Session(_ context.Context, tx store.Tx, sessionID string) error {
	tx.AfterCommit(func(context.Context) {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.cards = append(c.w.cards, sessionID)
	})
	return nil
}

func (c cards) Merged(ctx context.Context, tx store.Tx, _ string, sessionIDs ...string) error {
	for _, sessionID := range sessionIDs {
		if err := c.Session(ctx, tx, sessionID); err != nil {
			return err
		}
	}
	return nil
}
func (cards) Event(context.Context, store.Tx, string) error { return nil }
func (cards) Render(context.Context, store.Querier, string, time.Time) (string, error) {
	return "", nil
}

type notices struct{ w *world }

func (notices) EntryErrors(context.Context, store.Tx, string, string, []contracts.EntryError, time.Time) error {
	return nil
}
func (notices) DeliveryFailed(context.Context, store.Tx, int64, string, int32) error { return nil }
func (n notices) InputFailed(
	_ context.Context, tx store.Tx, sessionID string, kind contracts.InputKind, class string,
) error {
	tx.AfterCommit(func(context.Context) {
		n.w.mu.Lock()
		defer n.w.mu.Unlock()
		n.w.notices = append(n.w.notices, sessionID+" "+string(kind)+" "+class)
	})
	return nil
}

func (w *world) onRun(run func(ctx context.Context, turn contracts.Turn) (string, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.run = run
}

func (w *world) ran() []contracts.Turn {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.turns)
}

func (w *world) recorded() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.answers)
}

func (w *world) start(s *Service) (stop func()) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(w.ctx())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (w *world) settle(s *Service) {
	w.t.Helper()
	s.Wake()
	stop := w.start(s)
	defer stop()
	testkit.Eventually(w.t, patience, s.loop.Idle)
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.env.Store.Exec(w.ctx(), sql, args...)
	must(w.t, err)
}

func (w *world) list(sql string, args pgx.NamedArgs) string {
	w.t.Helper()
	found, err := store.Collect[string](w.ctx(), w.env.Store, sql, args)
	must(w.t, err)
	return strings.Join(found, " | ")
}

func (w *world) tx(fn func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	must(w.t, w.env.Store.InTx(w.ctx(), fn))
}

func (w *world) event(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class)
VALUES ($1, 'x', 'OPEN', 'LIVE', false, 'LOW', $2, $2, 'LOW')`, id, testkit.Now())
	}
}

func (w *world) mergeEvent(absorbed, survivor string) {
	w.t.Helper()
	w.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, absorbed, survivor)
}

func (w *world) item(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ($1, 'S14', $1, $2, 'NEW')`,
			id, testkit.Now())
	}
}

func (w *world) reopen(id string) {
	w.t.Helper()
	w.exec(`UPDATE tank.items SET status = 'NEW', session_id = NULL, outcome = NULL WHERE item_id = $1`, id)
}

func (w *world) itemState(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', status, coalesce(outcome, '-'), coalesce(session_id, '-')) FROM tank.items
WHERE item_id = @id`, pgx.NamedArgs{"id": id})
}

func (w *world) postItem(s *Service, to contracts.Address, id string, kind contracts.InputKind) contracts.Posted {
	w.t.Helper()
	var posted contracts.Posted
	w.tx(func(ctx context.Context, tx store.Tx) (err error) {
		posted, err = s.PostItem(ctx, tx, to, rows.Item{ItemID: id}, kind, 1)
		return err
	})
	return posted
}

func (w *world) post(s *Service, in contracts.Input) (posted contracts.Posted, err error) {
	w.t.Helper()
	err = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		posted, err = s.Post(ctx, tx, in)
		return err
	})
	return posted, err
}

func question(session string, id int64) contracts.Input {
	raw, err := json.Marshal(rows.QuestionPayload{Kind: "USER_QUESTION", SessionID: session, QuestionID: id})
	if err != nil {
		panic(err)
	}
	return contracts.Input{
		To: contracts.Address{SessionID: session, Question: true}, Kind: contracts.UserQuestion,
		Key: contracts.KeyQuestion(id), Payload: raw,
	}
}

func fired(event, watch string) contracts.Input {
	raw, err := json.Marshal(rows.ConditionPayload{Kind: "CONDITION_FIRED", EventID: event, WatchID: watch})
	if err != nil {
		panic(err)
	}
	return contracts.Input{
		To: contracts.Address{EventID: event}, Kind: contracts.ConditionFired, Key: contracts.KeyWatch(watch),
		Priority: 1, Payload: raw,
	}
}

func (w *world) mustPost(s *Service, in contracts.Input) string {
	w.t.Helper()
	posted, err := w.post(s, in)
	must(w.t, err)
	if posted.Duplicate {
		w.t.Fatal("duplicate", in.Key)
	}
	return posted.SessionID
}

func (w *world) session(id string) rows.Session {
	w.t.Helper()
	found, err := agentdb.Session(w.ctx(), w.env.Store, id)
	must(w.t, err)
	if found == nil {
		w.t.Fatal("no session", id)
	}
	return *found
}

func (w *world) waiting(id string) string {
	w.t.Helper()
	return w.list(`SELECT `+keyBySeq+` FROM tank.agent_messages WHERE session_id = @id AND seq IS NULL ORDER BY priority, id`,
		pgx.NamedArgs{"id": id})
}

func (w *world) read(id string) string {
	w.t.Helper()
	return w.list(`SELECT `+keyBySeq+` FROM tank.agent_messages WHERE session_id = @id AND seq IS NOT NULL AND kind = 'INPUT' ORDER BY seq`,
		pgx.NamedArgs{"id": id})
}

func (w *world) sessions() string {
	w.t.Helper()
	return w.list(`SELECT session_id FROM tank.agent_sessions ORDER BY session_id`, nil)
}

func (w *world) finishItem(id string) {
	w.exec(`UPDATE tank.items SET status = 'DONE' WHERE item_id = $1`, id)
}

func failing(class string) func(context.Context, contracts.Turn) (string, error) {
	return func(context.Context, contracts.Turn) (string, error) {
		return "", &contracts.TurnFailure{Type: class, Reason: "private text"}
	}
}

func (w *world) failTwice(s *Service) {
	w.t.Helper()
	w.settle(s)
	w.clock.Advance(pauseAfterFailure)
	w.settle(s)
}

func refusedWith(t *testing.T, err error, text string) {
	t.Helper()
	if fault.KindOf(err) != "PostRefused" || err.Error() != text {
		t.Fatalf("got %v, want %s", err, text)
	}
}

func (w *world) waitForLock() {
	w.t.Helper()
	testkit.Eventually(w.t, patience, func() bool {
		return w.list(`SELECT 'yes' FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' LIMIT 1`, nil) != ""
	})
}
