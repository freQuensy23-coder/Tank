//go:build integration

package dryrun

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type idle struct{}

func (idle) Run(ctx context.Context) error { <-ctx.Done(); return nil }
func (idle) Wake()                         {}

type mediaOnly struct{ contracts.SourcePolicy }

func (mediaOnly) IsFiltered(sourceID, _, _ string) bool { return sourceID == "S33" }
func (mediaOnly) Priority(string, string, string) int16 { return 1 }

type desk struct {
	world *World
	fail  string
}

func (desk) Wake() {}

func (d desk) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := d.answer(ctx); err != nil && ctx.Err() == nil {
			return err
		}
		if err := d.world.Clock.Sleep(ctx, 10*time.Millisecond); err != nil {
			return nil
		}
	}
	return nil
}

const deskSQL = `WITH article AS (SELECT item_id, observed_at, body, coalesce(relevance::text, 'none') AS relevance, (SELECT count(*) FROM tank.items) AS seen FROM tank.items WHERE status = 'NEW'),
story AS (INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
  SELECT 'EVT-' || item_id, body, 'OPEN', observed_at, observed_at FROM article RETURNING event_id),
talk AS (INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
  SELECT 'SES-' || item_id, 'EVT-' || item_id, 'OPEN', observed_at, observed_at, '{}', 'm', 'p' FROM article RETURNING session_id),
said AS (INSERT INTO tank.agent_messages (session_id, seq, kind, content, tokens_in, tokens_out)
  SELECT 'SES-' || item_id, n, 'ASSISTANT', '{}', 100, 10 FROM article, generate_series(1, 2) n RETURNING id),
made AS (INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, text, source_url, reason, model, prompt_version, build, created_at)
  SELECT 'DEC-' || item_id, 'EVT-' || item_id, 'SES-' || item_id, 'item:' || item_id, item_id, true, body, 'https://a.example/x',
    'article ' || seen || ' as ' || current_user || ', relevance ' || relevance, 'm', 'p', 'b', @now::timestamptz + interval '3 minutes' FROM article RETURNING item_id)
UPDATE tank.items i SET status = 'DONE', event_id = 'EVT-' || i.item_id, session_id = 'SES-' || i.item_id FROM article WHERE article.item_id = i.item_id`

func (d desk) answer(ctx context.Context) error {
	body, waiting, err := store.One[string](ctx, d.world.Store, `SELECT coalesce(body, '') FROM tank.items WHERE status = 'NEW'`, nil)
	if err != nil || !waiting {
		return err
	}
	if body != "" && body == d.fail {
		return fault.Runtime("The desk is closed")
	}
	_, err = store.Affected(ctx, d.world.Store, deskSQL, pgx.NamedArgs{"now": d.world.Clock.Now()})
	return err
}

func deps(t *testing.T, fail string) (Deps, func() []string) {
	t.Helper()
	address := testkit.AdminURL(t, testkit.Postgres(t))
	var mu sync.Mutex
	var databases []string
	made := Deps{
		ServerURL: address, Parallel: 2, Clock: clock.System{}, IDs: clock.SystemIDs{Clock: clock.System{}}, Log: slog.New(slog.DiscardHandler), Policy: mediaOnly{},
		Build: func(_ context.Context, w *World) (*Services, error) {
			mu.Lock()
			defer mu.Unlock()
			databases = append(databases, w.Database)
			return &Services{
				Pipeline: desk{world: w, fail: fail}, Sessions: idle{}, Sender: idle{}, Close: func(context.Context, []string) error { return nil },
			}, nil
		},
	}
	return made, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return databases
	}
}

func left(t *testing.T, address string, databases []string) int {
	t.Helper()
	admin, err := pgx.Connect(testkit.Context(t), address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(testkit.Context(t)) }()
	var count int
	if err := admin.QueryRow(testkit.Context(t), `SELECT count(*) FROM pg_database WHERE datname = ANY($1)`, databases).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestEveryCaseHasItsOwnDatabaseAndTime(t *testing.T) {
	d, databases := deps(t, "")
	found, err := Decide(testkit.Context(t), d, read(t, week))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range found {
		got = append(got, o.Case+" "+o.Item.ExternalID+" "+o.Reason+o.Failure)
		if !o.Sent || o.Text != o.Item.Body || o.SourceURL != "https://a.example/x" || o.Calls != 2 || o.Tokens != 220 ||
			o.Minutes < 2.9 || o.Minutes > 4 {
			t.Errorf("outcome %+v", o)
		}
	}
	if want := []string{"fees a article 1 as tank, relevance 1", "fees b article 2 as tank, relevance 1", "article-2 c article 1 as tank, relevance 0.62"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if made := databases(); len(made) != 2 || made[0] == made[1] || left(t, d.ServerURL, made) != 0 {
		t.Errorf("databases %v", made)
	}
}

func TestAFailedCaseDoesNotStopTheOthers(t *testing.T) {
	d, databases := deps(t, "Text")
	found, err := Decide(testkit.Context(t), d, read(t, week))
	if err != nil {
		t.Fatal(err)
	}
	if !found[0].Sent || found[1].Failure == "" || found[1].Sent || !found[2].Sent {
		t.Errorf("outcomes %+v", found)
	}
	if left(t, d.ServerURL, databases()) != 0 {
		t.Error("a database was left behind")
	}
}

func TestRoutingUsesOneDatabase(t *testing.T) {
	d, databases := deps(t, "")
	routing, err := Route(testkit.Context(t), d, read(t, week), false)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, article := range routing.Articles {
		order = append(order, article.ExternalID)
	}
	if !slices.Equal(order, []string{"c", "a", "b"}) || routing.Stories != 3 || len(databases()) != 1 {
		t.Errorf("%v in %d stories and %d databases", order, routing.Stories, len(databases()))
	}
}
