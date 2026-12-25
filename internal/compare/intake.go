package compare

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sources"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
)

const (
	intakeStep = 5 * time.Millisecond
	entryAge   = 2 * time.Hour
	longAgo    = 48 * time.Hour

	noPages = `NOT EXISTS (SELECT 1 FROM tank.items
WHERE status = 'NEW' AND content_hash IS NULL AND next_attempt_at <= @now)`

	opsChat     = -1002
	always      = 1.0
	scoreDigits = 8
	scoreRange  = 1 << 32
)

type Deps struct {
	Gen         *config.Generation
	DatabaseURL string
	Log         *slog.Logger
	Deadline    time.Duration
}

type intakeCase struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
	Feeds   []struct {
		SourceID string `json:"source_id"`
		Index    int    `json:"index"`
	} `json:"feeds"`
	Pages []struct {
		URL   string `json:"url"`
		Round int32  `json:"round"`
		Gzip  []byte `json:"gzip"`
	} `json:"pages"`
	Events []struct {
		EntityID  string        `json:"entity_id"`
		TokenID   string        `json:"token_id"`
		Statement string        `json:"statement"`
		Stage     string        `json:"stage"`
		Entities  []rows.Entity `json:"entities"`
		TokenIDs  []string      `json:"tokens_mentioned"`
		KnownAt   *time.Time    `json:"known_at"`
		Lifecycle string        `json:"lifecycle"`
		Session   string        `json:"session"`
	} `json:"events"`
	Items []record.Record `json:"items"`
}

type still struct{ at time.Time }

func (s still) Now() time.Time { return s.at }

func (still) Mono() time.Duration { return clock.System{}.Mono() }

func (still) Sleep(ctx context.Context, _ time.Duration) error {
	return clock.System{}.Sleep(ctx, intakeStep)
}

func (still) Jitter(low, _ time.Duration) time.Duration { return low }

type page struct {
	round int32
	body  []byte
}

type site struct {
	pages map[string]page
	round atomic.Int32
}

func (s *site) page(address string) ([]byte, bool) {
	found, ok := s.pages[address]
	if !ok || found.round > s.round.Load() {
		return nil, false
	}
	return found.body, true
}

func (s *site) RoundTrip(r *http.Request) (*http.Response, error) {
	answer := &http.Response{
		StatusCode: http.StatusOK, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Request: r,
	}
	body, ok := s.page(r.URL.String())
	if !ok {
		answer.StatusCode = http.StatusNotFound
	}
	answer.Body, answer.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	return answer, nil
}

func (s *site) Fetch(_ context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	body, ok := s.page(r.URL)
	if !ok {
		return captureapi.FetchResponse{StatusCode: http.StatusNotFound}, nil
	}
	return captureapi.FetchResponse{StatusCode: http.StatusOK, BodyB64: body}, nil
}

func (*site) Repair(
	context.Context, string, time.Time, time.Time, time.Duration,
) (map[string]captureapi.Repaired, error) {
	return nil, fault.Value("The comparison repairs no market data")
}

func (*site) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, false }

type silence struct{}

func (silence) Items(context.Context, store.Tx, ...string) error { return nil }

func (silence) Session(context.Context, store.Tx, string) error           { return nil }
func (silence) Merged(context.Context, store.Tx, string, ...string) error { return nil }

func (silence) Event(context.Context, store.Tx, string) error { return nil }

func (silence) Render(context.Context, store.Querier, string, time.Time) (string, error) {
	return "", nil
}

func (silence) EntryErrors(context.Context, store.Tx, string, string, []contracts.EntryError, time.Time) error {
	return nil
}

func (silence) DeliveryFailed(context.Context, store.Tx, int64, string, int32) error { return nil }

func (silence) InputFailed(context.Context, store.Tx, string, contracts.InputKind, string) error {
	return nil
}

func (silence) Posts(context.Context, string, []string, map[string]string) (contracts.XScan, error) {
	return contracts.XScan{}, fault.Value("The comparison reads no posts of X")
}

func (silence) Check(context.Context, bool) ([]record.Record, error) { return nil, nil }

type chance struct{}

func (chance) PromptVersion() string { return "compare" }

func (chance) Score(_ context.Context, question contracts.Question, state any) (float64, contracts.Usage, error) {
	digest, err := record.SHA256(record.Record{"question": question.Name, "state": state})
	if err != nil {
		return 0, contracts.Usage{}, err
	}
	n, err := strconv.ParseUint(digest[:scoreDigits], 16, 64)
	return float64(n) / scoreRange, contracts.Usage{TokensIn: 1, TokensOut: 1}, err
}

type intake struct {
	given      intakeCase
	store      *store.Store
	clock      still
	sources    *sources.Service
	policy     contracts.SourcePolicy
	parser     contracts.SourceParser
	pipeline   *pipeline.Pipeline
	views      *pipeline.Views
	site       *site
	urls       map[string][]string
	configured map[string]record.Record
	names      map[string]string
}

func Intake(ctx context.Context, raw []byte, d Deps) (_ *Document, err error) {
	i := &intake{names: map[string]string{}}
	if err := json.Unmarshal(raw, &i.given); err != nil || i.given.Version != 1 {
		return nil, fault.Value("The case of recorded bodies cannot be read")
	}
	i.clock = still{at: i.given.At}
	if i.store, err = store.Open(ctx, store.Config{URL: d.DatabaseURL}); err != nil {
		return nil, err
	}
	defer i.store.Close()
	if err := i.assemble(d.Gen, d.Log); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.Deadline)
	defer cancel()
	for _, step := range []func(context.Context) error{i.seed, i.read, i.place, i.decide} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	return i.document(ctx)
}

func (i *intake) assemble(gen *config.Generation, log *slog.Logger) error {
	i.site = &site{pages: map[string]page{}}
	i.site.round.Store(1)
	for _, given := range i.given.Pages {
		packed, err := gzip.NewReader(bytes.NewReader(given.Gzip))
		if err != nil {
			return err
		}
		body, err := io.ReadAll(packed)
		if err != nil {
			return err
		}
		i.site.pages[given.URL] = page{round: given.Round, body: body}
	}
	configured, err := gen.YAML("sources")
	if err != nil {
		return err
	}
	i.urls, i.configured = map[string][]string{}, map[string]record.Record{}
	for _, value := range record.List(configured, "sources") {
		source, _ := value.(record.Record)
		id := record.Str(source, "source_id")
		i.configured[id] = source
		for _, feed := range record.List(source, "feeds") {
			row, _ := feed.(record.Record)
			i.urls[id] = append(i.urls[id], record.Str(row, "url"))
		}
	}
	parser, err := sourceparse.New(sourceparse.Deps{})
	if err != nil {
		return err
	}
	i.parser = parser
	if i.policy, err = sources.NewPolicy(gen); err != nil {
		return err
	}
	if i.sources, err = sources.New(sources.Deps{
		Store: i.store, Gen: gen, Clock: i.clock, Log: log, Budgets: ratebudget.New(clock.NewFake(i.given.At)),
		Transport: i.site, Capture: i.site, SourceParser: parser, XPosts: silence{}, OpsCards: silence{}, Notices: silence{},
	}); err != nil {
		return err
	}
	messages, err := outbox.New(outbox.Deps{Store: i.store, Clock: i.clock})
	if err != nil {
		return err
	}
	sheets, err := tokensheet.New(tokensheet.Deps{
		Store: i.store, Gen: gen, Clock: i.clock, Outbox: messages, OpsChat: opsChat,
	})
	if err != nil {
		return err
	}
	posted, err := session.New(session.Deps{
		Store: i.store, Gen: gen, Clock: i.clock, IDs: clock.SystemIDs{}, Log: log, TokenSheets: sheets, OpsCards: silence{},
	})
	if err != nil {
		return err
	}
	if i.pipeline, err = pipeline.New(pipeline.Deps{
		Store: i.store, Gen: gen, Clock: i.clock, Log: log, Classifier: chance{}, Sessions: posted, OpsCards: silence{},
	}); err != nil {
		return err
	}
	i.views, err = pipeline.NewViews(gen)
	return err
}

func (i *intake) seed(ctx context.Context) error {
	ids := clock.SystemIDs{}
	for _, given := range i.given.Events {
		id, known := ids.NewID("EVT"), i.clock.at.Add(-entryAge)
		i.names[id] = given.Statement
		if given.KnownAt != nil {
			known = *given.KnownAt
		}
		if given.Entities == nil {
			given.Entities, given.TokenIDs = []rows.Entity{{EntityID: given.EntityID, Role: "ACTOR"}}, []string{given.TokenID}
		}
		entities, err := json.Marshal(given.Entities)
		if err != nil {
			return err
		}
		if _, err := i.store.Exec(ctx, `INSERT INTO tank.events
	(event_id, statement, entities, token_ids, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ($1, $2, $3::text::jsonb, $4, $5, $6, false, 'LOW', $7, $7)`, id, given.Statement, string(entities), given.TokenIDs,
			cmp.Or(given.Lifecycle, string(rows.LifecycleOpen)), given.Stage, known); err != nil {
			return err
		}
		status := cmp.Or(given.Session, string(rows.SessionOpen))
		if _, err := i.store.Exec(ctx, `INSERT INTO tank.agent_sessions
	(session_id, event_id, status, opened_at, last_input_at, closed_at, sheet_revisions, model, prompt_version)
VALUES ($1, $2, $3, $4, $4, CASE WHEN $3 <> 'OPEN' THEN $4::timestamptz END, '{}', 'compare', 'compare')`,
			ids.NewID("SES"), id, status, known); err != nil {
			return err
		}
	}
	return nil
}

func (i *intake) read(ctx context.Context) error {
	for source, urls := range i.urls {
		if _, err := i.store.Exec(ctx, `INSERT INTO tank.feeds (source_id, feed, cursor, last_poll_at, last_ok_at)
SELECT $1::text, url, '{}', $3, $3 FROM unnest($2::text[]) AS t(url) ON CONFLICT (source_id, feed)
DO UPDATE SET last_poll_at = excluded.last_poll_at, last_ok_at = excluded.last_ok_at`, source, urls, i.clock.at); err != nil {
			return err
		}
	}
	err := i.during(ctx, i.sources.Run, func(ctx context.Context) error {
		for _, feed := range i.given.Feeds {
			key := pgx.NamedArgs{
				"source": feed.SourceID, "feed": i.urls[feed.SourceID][feed.Index], "now": i.clock.at, "old": i.clock.at.Add(-longAgo),
			}
			if _, err := store.Affected(ctx, i.store, `UPDATE tank.feeds SET last_poll_at = @old, not_before = NULL
WHERE source_id = @source AND feed = @feed`, key); err != nil {
				return err
			}
			if err := i.until(ctx, `SELECT (SELECT cardinality(recent_reads) > 0 FROM tank.feeds WHERE source_id = @source AND feed = @feed)
AND `+noPages, key); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	i.site.round.Store(2)
	now := pgx.NamedArgs{"now": i.clock.at}
	if _, err := store.Affected(ctx, i.store,
		`UPDATE tank.items SET next_attempt_at = @now WHERE status = 'NEW' AND content_hash IS NULL`, now); err != nil {
		return err
	}
	return i.during(ctx, i.sources.Run, func(ctx context.Context) error { return i.until(ctx, `SELECT `+noPages, now) })
}

func (i *intake) decide(ctx context.Context) error {
	if _, err := store.Affected(ctx, i.store, `UPDATE tank.items SET next_attempt_at = @later
WHERE status = 'NEW' AND content_hash IS NOT NULL`, pgx.NamedArgs{"later": i.clock.at.Add(longAgo)}); err != nil {
		return err
	}
	ids, err := store.Collect[string](ctx, i.store, `SELECT item_id FROM tank.items
WHERE status = 'NEW' AND content_hash IS NOT NULL ORDER BY source_id COLLATE "C", external_id COLLATE "C"`, nil)
	if err != nil {
		return err
	}
	return i.during(ctx, i.pipeline.Run, func(ctx context.Context) error {
		for _, id := range ids {
			key := pgx.NamedArgs{"id": id, "now": i.clock.at}
			if _, err := store.Affected(ctx, i.store, `UPDATE tank.items SET next_attempt_at = @now WHERE item_id = @id`, key); err != nil {
				return err
			}
			i.pipeline.Wake()
			if err := i.until(ctx, `SELECT status <> 'NEW' OR next_attempt_at > @now FROM tank.items WHERE item_id = @id`, key); err != nil {
				return err
			}
		}
		return nil
	})
}

func (i *intake) during(ctx context.Context, run, work func(context.Context) error) error {
	running, stop := context.WithCancel(ctx)
	defer stop()
	var group sync.WaitGroup
	var ended error
	group.Go(func() {
		defer stop()
		ended = run(running)
	})
	err := work(running)
	if running.Err() != nil && ctx.Err() == nil {
		group.Wait()
		return ended
	}
	stop()
	group.Wait()
	return err
}

func (i *intake) until(ctx context.Context, question string, args pgx.NamedArgs) error {
	for {
		done, _, err := store.One[bool](ctx, i.store, question, args)
		if err != nil || done {
			return err
		}
		if err := i.clock.Sleep(ctx, intakeStep); err != nil {
			return err
		}
	}
}

func (i *intake) document(ctx context.Context) (*Document, error) {
	ids, err := store.Collect[string](ctx, i.store, `SELECT item_id FROM tank.items WHERE content_hash IS NOT NULL
ORDER BY item_id COLLATE "C"`, nil)
	if err != nil {
		return nil, err
	}
	found, placed, d := map[string]*rows.Item{}, map[string]bool{}, NewDocument()
	for _, given := range i.given.Items {
		placed[items.ID(record.Str(given, "source_id"), items.ExternalID(record.Str(given, "external_id")))] = true
	}
	for _, id := range ids {
		if found[id], err = newsdb.Get(ctx, i.store, id); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		item := found[id]
		if item.Status == rows.ItemDuplicate {
			original := found[*item.DuplicateOf]
			if err := d.Add(Routing, record.Record{
				"source_id": item.SourceID, "external_id": item.ExternalID, "duplicate": true,
				"original": []any{original.SourceID, original.ExternalID},
			}); err != nil {
				return nil, err
			}
			continue
		}
		view := without(i.views.Item(*item), "item_id", items.MetaRepository)
		view["external_id"] = item.ExternalID
		if !placed[id] {
			if err := d.Add(Parsed, view); err != nil {
				return nil, err
			}
		}
		if err := d.Add(Routing, i.decision(item)); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (i *intake) decision(item *rows.Item) record.Record {
	row := record.Record{
		"source_id": item.SourceID, "external_id": item.ExternalID, "duplicate": false, "score": nil, "filter": "ALWAYS",
		"state": string(item.Status), "route": nil, "basis": nil, "event": nil, "scores": record.Record{},
	}
	if item.Relevance != nil && *item.Relevance != always {
		row["score"], row["filter"] = item.Relevance, "SEND"
	}
	switch item.Status {
	case rows.ItemFilteredOut:
		row["state"], row["filter"] = "SKIPPED", "SKIP"
	case rows.ItemWithAgent:
		row["state"] = "ROUTED"
	case rows.ItemNew:
		row["state"] = "WAITING"
	}
	if item.Route == nil {
		return row
	}
	scores := record.Record{}
	for _, id := range slices.Sorted(slices.Values(item.Route.Candidates)) {
		scores[i.names[id]] = item.Route.Scores[id]
	}
	row["scores"] = scores
	for name, value := range map[string]string{
		"route": item.Route.Decision, "basis": item.Route.Basis, "event": i.names[item.Route.EventID],
	} {
		if value != "" {
			row[name] = value
		}
	}
	return row
}
