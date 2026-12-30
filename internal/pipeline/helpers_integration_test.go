//go:build integration

package pipeline

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const patience = time.Minute

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

type quickClock struct{ *clock.Fake }

func (quickClock) Sleep(ctx context.Context, _ time.Duration) error {
	return clock.System{}.Sleep(ctx, 5*time.Millisecond)
}

type classifier struct {
	mu    sync.Mutex
	asked []string
	score func(ctx context.Context, name, text string) (float64, contracts.Usage, error)
}

func (*classifier) PromptVersion() string { return "test" }

func (c *classifier) Score(ctx context.Context, question contracts.Question, state any) (float64, contracts.Usage, error) {
	part, field := "item", "title"
	if question.Name == "same_event" {
		part, field = "event", "statement"
	}
	view, _ := state.(record.Object).Get(part)
	value, _ := view.(record.Object).Get(field)
	text, _ := value.(string)
	c.mu.Lock()
	c.asked = append(c.asked, text)
	score := c.score
	c.mu.Unlock()
	return score(ctx, question.Name, text)
}

func (c *classifier) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	asked := c.asked
	c.asked = nil
	return strings.Join(asked, " ")
}

type cards struct {
	contracts.OpsCards
	mu      sync.Mutex
	touched []string
	fail    error
}

func (c *cards) Items(_ context.Context, tx store.Tx, ids ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil {
		return c.fail
	}
	tx.AfterCommit(func(context.Context) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.touched = append(c.touched, ids...)
	})
	return nil
}

func (c *cards) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	touched := c.touched
	c.touched = nil
	return strings.Join(touched, " ")
}

func (c *cards) refuse(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = err
}

type world struct {
	t        *testing.T
	env      *testkit.Env
	p        *Pipeline
	sessions *session.Service
	model    *classifier
	cards    *cards
	lost     chan struct{}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	env := testkit.NewEnv(t)
	w := &world{t: t, env: env, cards: &cards{}, lost: make(chan struct{})}
	w.model = &classifier{score: func(context.Context, string, string) (float64, contracts.Usage, error) {
		t.Error("Decision-1 must not be asked")
		return 0, contracts.Usage{}, nil
	}}
	var err error
	w.sessions, err = session.New(session.Deps{
		Store: env.Store, Gen: env.Gen, Clock: env.Clock, IDs: env.IDs, OpsCards: w.cards, Lost: w.lost,
	})
	must(t, err)
	w.p, err = New(Deps{
		Store: env.Store, Gen: env.Gen, Clock: quickClock{env.Clock}, IDs: env.IDs, Log: slog.New(slog.DiscardHandler), Lost: w.lost,
		Classifier: w.model, Sessions: w.sessions, OpsCards: w.cards,
	})
	must(t, err)
	return w
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

func (w *world) scores(scores map[string]float64) {
	w.model.mu.Lock()
	defer w.model.mu.Unlock()
	w.model.score = func(_ context.Context, _, text string) (float64, contracts.Usage, error) {
		return scores[text], contracts.Usage{TokensIn: 10, TokensOut: 1}, nil
	}
}

func (w *world) onScore(score func(ctx context.Context, name, text string) (float64, contracts.Usage, error)) {
	w.model.mu.Lock()
	defer w.model.mu.Unlock()
	w.model.score = score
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

func (w *world) thresholds(text string) {
	w.t.Helper()
	gen, err := config.NewTestGeneration(w.env.Gen.Settings(), map[string][]byte{"thresholds.yaml": []byte(text + "\n")}, "c", "v")
	must(w.t, err)
	w.p.Gen = gen
}

func ptr[T any](value T) *T { return &value }

func (w *world) item(id, source, title string, change ...func(*rows.Item)) {
	w.t.Helper()
	item := rows.Item{
		ItemID: id, SourceID: source, ExternalID: id, Title: &title, Body: ptr(""), ContentHash: ptr("hash " + id),
		ObservedAt: w.env.Clock.Now(), Status: rows.ItemNew, Priority: 1, Relevance: ptr(1.0), Meta: record.Record{},
	}
	for _, apply := range change {
		apply(&item)
	}
	if source == releaseSource && item.Feed != nil {
		item.Meta[items.MetaRepository] = Repository(*item.Feed)
	}
	if assets := InstrumentAssets(source, *item.Body); assets != nil {
		item.Meta[items.MetaAssets] = assets
	}
	must(w.t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Insert(ctx, tx, item)
		return err
	}))
}

func unscored(item *rows.Item) { item.Relevance = nil }

func from(feed string) func(*rows.Item) {
	return func(item *rows.Item) { item.Feed = &feed }
}

func (w *world) event(id, entity string, age time.Duration) {
	w.t.Helper()
	w.named(id, id, entity, age)
}

func (w *world) named(id, statement, entity string, age time.Duration) {
	w.t.Helper()
	at := w.env.Clock.Now().Add(-age)
	w.exec(`INSERT INTO tank.events (event_id, statement, entities, lifecycle, known_at, last_news_at)
VALUES ($1, $4, jsonb_build_array(jsonb_build_object('entity_id', $2::text, 'role', 'SUBJECT')), 'OPEN', $3, $3)`,
		id, entity, at, statement)
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('s-' || $1::text, $1, 'OPEN', $2, $2, '{}', 'm', 'p')`, id, at)
}

func (w *world) lifecycle(id, lifecycle string, into *string) {
	w.t.Helper()
	w.exec(`UPDATE tank.events SET lifecycle = $2, merged_into = $3 WHERE event_id = $1`, id, lifecycle, into)
}

func (w *world) state(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', status, coalesce(outcome, '-'), coalesce(route->>'decision', '-'),
	coalesce(route->>'event_id', '-'), attempts) FROM tank.items WHERE item_id = @id`, pgx.NamedArgs{"id": id})
}

func (w *world) paid(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', scoring_calls, scoring_tokens_in, scoring_tokens_out) FROM tank.items WHERE item_id = @id`,
		pgx.NamedArgs{"id": id})
}

func (w *world) get(id string) rows.Item {
	w.t.Helper()
	item, err := newsdb.Get(w.ctx(), w.env.Store, id)
	must(w.t, err)
	if item == nil {
		w.t.Fatal("no item", id)
	}
	return *item
}

func (w *world) message(id string) json.RawMessage {
	w.t.Helper()
	found, _, err := store.One[json.RawMessage](w.ctx(), w.env.Store,
		`SELECT m.content->'payload' FROM tank.agent_messages m JOIN tank.items i USING (session_id)
WHERE i.item_id = @id AND m.dedup_key LIKE 'item:' || i.item_id || '%' ORDER BY m.id DESC LIMIT 1`, pgx.NamedArgs{"id": id})
	must(w.t, err)
	return found
}

func (w *world) run(work func()) {
	w.t.Helper()
	ctx, stop := context.WithCancel(w.ctx())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.p.Run(ctx)
	}()
	defer func() {
		stop()
		<-done
	}()
	work()
}

func (w *world) settle() {
	w.t.Helper()
	w.p.Wake()
	w.run(func() { testkit.Eventually(w.t, patience, w.p.Idle) })
}
