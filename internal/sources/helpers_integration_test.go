//go:build integration

package sources

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const patience = 20 * time.Second

var errPlanned = errors.New("planned failure")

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

type testClock struct {
	*clock.Fake
	mu     sync.Mutex
	slept  []string
	moving bool
}

func (c *testClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.slept = append(c.slept, d.String())
	moving := c.moving
	c.mu.Unlock()
	if moving {
		return c.Fake.Sleep(ctx, d)
	}
	return clock.System{}.Sleep(ctx, 5*time.Millisecond)
}

func (c *testClock) sleeps() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	slept := c.slept
	c.slept = nil
	return strings.Join(slept, " ")
}

type cards struct {
	contracts.OpsCards
	mu      sync.Mutex
	touched []string
	fail    error
	look    func(ctx context.Context, tx store.Tx)
}

func (c *cards) Items(ctx context.Context, tx store.Tx, ids ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.look != nil {
		c.look(ctx, tx)
	}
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

func (c *cards) refuse(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = err
}

func (c *cards) take() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	touched := len(c.touched)
	c.touched = nil
	return touched
}

type notices struct {
	contracts.Notices
	mu   sync.Mutex
	sent []string
	fail bool
}

func (n *notices) EntryErrors(
	ctx context.Context, tx store.Tx, sourceID, _ string, errs []contracts.EntryError, _ time.Time,
) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fail {
		_, err := tx.Exec(ctx, `SELECT no_such_column`)
		return err
	}
	reasons := make([]string, len(errs))
	for i, one := range errs {
		reasons[i] = one.Reason
		if one.ProposalID != "" {
			reasons[i] += " " + one.ProposalID
		}
	}
	line := sourceID + " " + strings.Join(reasons, ",")
	tx.AfterCommit(func(context.Context) {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.sent = append(n.sent, line)
	})
	return nil
}

func (n *notices) refuse(fail bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fail = fail
}

func (n *notices) take() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	sent := n.sent
	n.sent = nil
	return strings.Join(sent, " | ")
}

type publisher struct {
	mu     sync.Mutex
	pages  map[string]http.HandlerFunc
	called []string
}

func (p *publisher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.called = append(p.called, r.URL.RequestURI())
	page := p.pages[r.URL.Path]
	p.mu.Unlock()
	if page == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	page(w, r)
}

func (p *publisher) on(path string, page http.HandlerFunc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pages[path] = page
}

func (p *publisher) calls() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	called := p.called
	p.called = nil
	return strings.Join(called, " ")
}

func answer(body string, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		_, _ = io.WriteString(w, body)
	}
}

func status(code int, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(code)
	}
}

type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) take(part string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []string
	for _, line := range strings.Split(l.buf.String(), "\n") {
		if strings.Contains(line, part) {
			found = append(found, line)
		}
	}
	l.buf.Reset()
	return found
}

type world struct {
	t       *testing.T
	env     *testkit.Env
	gen     *config.Generation
	s       *Service
	clock   *testClock
	site    *publisher
	cards   *cards
	notices *notices
	x       *posts
	logs    *logs
	lost    chan struct{}
}

func newWorld(t *testing.T, sources ...any) *world {
	t.Helper()
	env := testkit.NewEnv(t)
	w := &world{
		t: t, env: env, gen: env.Gen, clock: &testClock{Fake: env.Clock}, site: &publisher{pages: map[string]http.HandlerFunc{}},
		cards: &cards{}, notices: &notices{}, x: &posts{}, logs: &logs{}, lost: make(chan struct{}),
	}
	if len(sources) > 0 {
		w.gen = sourcesOnly(t, env.Gen, sources)
	}
	w.restart()
	return w
}

func (w *world) restart() {
	w.t.Helper()
	parser, err := sourceparse.New(sourceparse.Deps{})
	must(w.t, err)
	w.s, err = New(Deps{
		Store: w.env.Store, Gen: w.gen, Clock: w.clock, Budgets: ratebudget.New(testkit.Clock()), SourceParser: parser,
		Log: slog.New(slog.NewTextHandler(w.logs, nil)), Transport: testkit.Transport(w.t, w.site), Lost: w.lost,
		XPosts: w.x, OpsCards: w.cards, Notices: w.notices,
	})
	must(w.t, err)
	w.s.Capture = capture{w.s}
	must(w.t, w.s.ensure(w.ctx()))
}

func (w *world) ctx() context.Context { return testkit.Context(w.t) }

func (w *world) poll(sourceID string, index int) {
	w.t.Helper()
	w.s.poll(w.ctx(), feedAt(w.s, sourceID, index))
}

func (w *world) read() {
	w.t.Helper()
	for _, f := range w.s.feeds() {
		w.s.poll(w.ctx(), f)
	}
}

func (w *world) during(run func(ctx context.Context) error, work func()) {
	w.t.Helper()
	ctx, stop := context.WithCancel(w.ctx())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = run(ctx)
	}()
	defer func() {
		stop()
		<-done
	}()
	work()
}

func (w *world) readArticles() {
	w.t.Helper()
	w.s.articles.Wake()
	w.during(func(ctx context.Context) error { return w.s.articles.Run(ctx, articles{w.s}) }, func() {
		testkit.Eventually(w.t, patience, w.s.articles.Idle)
	})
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

func (w *world) items() string {
	w.t.Helper()
	return w.list(`SELECT external_id || ' ' || status FROM tank.items ORDER BY external_id COLLATE "C"`, nil)
}

func (w *world) known() {
	w.t.Helper()
	w.exec(`UPDATE tank.feeds SET last_ok_at = $1, last_poll_at = $1`, w.clock.Now().Add(-time.Hour))
}

func (w *world) feed(index int) rows.Feed {
	w.t.Helper()
	found, err := newsdb.Feeds(w.ctx(), w.env.Store)
	must(w.t, err)
	f := w.s.feeds()[index]
	at := slices.IndexFunc(found, func(row rows.Feed) bool { return row.SourceID == f.source.id && row.Feed == f.key })
	if at < 0 {
		w.t.Fatal("no row of", f.label())
	}
	return found[at]
}

func (w *world) state(index int) string {
	w.t.Helper()
	row := w.feed(index)
	ok, failure := "never", "-"
	if row.LastOkAt != nil {
		ok = row.LastOkAt.Sub(testkit.Now()).String()
	}
	if row.LastError != nil {
		failure = *row.LastError
	}
	return fmt.Sprintf("%s ok %s %v error %s", compact(w.t, row.Cursor), ok, row.RecentReads, failure)
}

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	value, err := record.Decode(raw)
	must(t, err)
	written, err := record.Canonical(value)
	must(t, err)
	return written
}

func (w *world) item(externalID string) rows.Item {
	w.t.Helper()
	id := w.list(`SELECT item_id FROM tank.items WHERE external_id = @id`, pgx.NamedArgs{"id": externalID})
	item, err := newsdb.Get(w.ctx(), w.env.Store, id)
	must(w.t, err)
	if item == nil {
		w.t.Fatal("no item", externalID)
	}
	return *item
}

func ptr[T any](value T) *T { return &value }

func feedOf(url, kind string, more ...any) record.Record {
	row := record.Record{"url": url, "kind": kind}
	for i := 0; i < len(more); i += 2 {
		row[more[i].(string)] = more[i+1]
	}
	return row
}

func sourceOf(id string, feeds ...any) record.Record {
	return record.Record{"source_id": id, "name": "Name of " + id, "feeds": feeds}
}

type news struct{ id, title, text, date string }

func rss(entries ...news) string {
	var out strings.Builder
	out.WriteString(`<rss version="2.0"><channel><title>x</title>`)
	for _, one := range entries {
		out.WriteString("<item>")
		if one.id != "" {
			out.WriteString("<guid>" + one.id + "</guid><link>https://e.org/" + one.id + "</link>")
		}
		if one.date == "" {
			one.date = "Wed, 23 Dec 2026 12:00:00 GMT"
		}
		out.WriteString("<title>" + one.title + "</title><description>" + one.text + "</description><pubDate>" + one.date +
			"</pubDate></item>")
	}
	out.WriteString("</channel></rss>")
	return out.String()
}

func release(id string) news { return news{id: id, title: "Release " + id, text: "Body of " + id} }

func body(t *testing.T, name string) string {
	t.Helper()
	packed, err := os.Open(filepath.Join("..", "sourceparse", "testdata", "bodies", name))
	must(t, err)
	defer func() { _ = packed.Close() }()
	reader, err := gzip.NewReader(packed)
	must(t, err)
	raw, err := io.ReadAll(reader)
	must(t, err)
	return string(raw)
}

func bodyOf(raw []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(raw)) }
