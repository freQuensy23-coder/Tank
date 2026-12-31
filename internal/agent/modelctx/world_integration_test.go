//go:build integration

package modelctx

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	sessionID   = "SES-00000000000000000000000001"
	eventID     = "EVT-00000000000000000000000001"
	itemID      = "ITM-00000000000000000000000001"
	milestoneID = "MST-00000000000000000000000001"
)

type givenItem struct {
	Source struct {
		SourceID string `json:"source_id"`
	} `json:"source"`
	Stored struct {
		Title              *string         `json:"title"`
		Body               *string         `json:"body"`
		URL                *string         `json:"url"`
		ObservedAt         time.Time       `json:"observed_at"`
		PublishedAt        *time.Time      `json:"published_at"`
		PublishedPrecision *rows.Precision `json:"published_precision"`
		Meta               json.RawMessage `json:"meta"`
	} `json:"stored"`
}

type world struct {
	t       *testing.T
	store   *store.Store
	context *Context
	session rows.Session
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func build(t testing.TB) *Context {
	t.Helper()
	current := testkit.Generation(t)
	const contract = "skills/tank-event-analyst/tools.json"
	tools, err := current.Bytes(contract)
	must(t, err)
	files := map[string][]byte{contract: tools}
	for _, name := range []string{"registry.yaml", "sources.yaml"} {
		raw, err := os.ReadFile(filepath.Join("../../toolargs/testdata/config", name))
		must(t, err)
		files[name] = raw
	}
	gen, err := config.NewTestGeneration(current.Settings(), files, "test", "test")
	must(t, err)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	declared, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	c, err := New(Deps{Gen: gen, ToolContract: declared})
	must(t, err)
	return c
}

func newWorld(t *testing.T) *world {
	t.Helper()
	now := testkit.Now()
	w := &world{t: t, store: testkit.Postgres(t), context: build(t), session: rows.Session{
		SessionID: sessionID, EventID: eventID, Status: rows.SessionOpen, OpenedAt: now, LastInputAt: now,
		TurnStartedAt: &now, Model: "m", PromptVersion: "p",
	}}
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.Create(ctx, tx, rows.Event{
			EventID: eventID, Statement: "The fee is live", TokenIDs: []string{"uniswap:UNI"}, Lifecycle: rows.LifecycleOpen,
			KnownAt: now, LastNewsAt: now,
		}); err != nil {
			return err
		}
		return agentdb.AddSession(ctx, tx, w.session)
	})
	return w
}

func (w *world) inTx(run func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	must(w.t, w.store.InTx(testkit.Context(w.t), run))
}

func (w *world) addItem(given givenItem) {
	w.t.Helper()
	meta, err := record.DecodeRecord(given.Stored.Meta)
	must(w.t, err)
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Insert(ctx, tx, rows.Item{
			ItemID: itemID, SourceID: given.Source.SourceID, ExternalID: itemID, Title: given.Stored.Title,
			Body: given.Stored.Body, URL: given.Stored.URL, ObservedAt: given.Stored.ObservedAt,
			PublishedAt: given.Stored.PublishedAt, PublishedPrecision: given.Stored.PublishedPrecision,
			Meta: meta, Status: rows.ItemNew,
		})
		return err
	})
}

func (w *world) message(kind contracts.InputKind, payload any) (string, error) {
	w.t.Helper()
	raw, err := json.Marshal(payload)
	must(w.t, err)
	return w.context.Message(testkit.Context(w.t), w.store, w.session, kind, raw)
}

func (w *world) shown(kind contracts.InputKind, payload any) (content record.Record, last string) {
	w.t.Helper()
	text, err := w.message(kind, payload)
	must(w.t, err)
	data, last, found := strings.Cut(text, "\n\n")
	if !found {
		w.t.Fatalf("the message has no last line: %s", text)
	}
	content, err = record.DecodeRecord([]byte(data))
	must(w.t, err)
	return content, last
}
