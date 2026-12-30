package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/decide"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	Session      = "SES-1"
	Event        = "EVT-00000000000000000000000001"
	OtherSession = "SES-2"
	Other        = "EVT-00000000000000000000000002"
	Article      = "ITM-00000000000000000000000001"
	Second       = "ITM-00000000000000000000000002"
	Token        = "world:WLD"

	Statement      = "World opens access"
	OtherStatement = "World launches a card"

	AlertChat = int64(-100)
)

type World struct {
	T        *testing.T
	Store    *store.Store
	Admin    *pgx.Conn
	Clock    *clock.Fake
	IDs      *clock.SeqIDs
	Gen      *config.Generation
	Folder   string
	Market   *Market
	Truth    *Truth
	Outbox   *Outbox
	Sessions *Sessions
	Ops      *OpsCards
	Notices  *Notices
	Sheets   *Sheets
	Tools    *eventtools.Dispatcher

	calls, truths int
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func New(t *testing.T) *World {
	t.Helper()
	w := &World{
		T: t, Store: testkit.Postgres(t), IDs: clock.NewSeqIDs(), Gen: testkit.Generation(t), Folder: t.TempDir(),
	}
	w.Admin = testkit.Admin(t, w.Store)
	_, err := w.Admin.Exec(testkit.Context(t), "SET session_replication_role = replica")
	Must(t, err)
	Must(t, os.Mkdir(filepath.Join(w.Folder, "workspace"), 0o755))
	w.Reset()
	return w
}

func (w *World) Reset() {
	w.T.Helper()
	for _, table := range []string{
		"telegram_messages", "decisions", "milestones", "token_analyses", "agent_messages", "items", "agent_sessions", "events",
	} {
		w.SQL("DELETE FROM tank." + table)
	}
	w.Clock, w.truths = testkit.Clock(), 0
	w.Market, w.Truth, w.Sheets = &Market{}, &Truth{world: w}, &Sheets{}
	w.Outbox, w.Sessions, w.Ops, w.Notices = &Outbox{clock: w.Clock}, &Sessions{folder: w.Folder}, &OpsCards{}, &Notices{}
	w.Tools = w.dispatcher()
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		for _, story := range []struct{ event, session, statement string }{
			{Event, Session, Statement}, {Other, OtherSession, OtherStatement},
		} {
			if err := eventsdb.Create(ctx, tx, rows.Event{
				EventID: story.event, Statement: story.statement, Lifecycle: rows.LifecycleOpen,
				KnownAt: w.Clock.Now(), LastNewsAt: w.Clock.Now(),
			}); err != nil {
				return err
			}
			if err := agentdb.AddSession(ctx, tx, rows.Session{
				SessionID: story.session, EventID: story.event, Status: rows.SessionOpen, OpenedAt: w.Clock.Now(),
				LastInputAt: w.Clock.Now(), Model: "model", PromptVersion: "prompt",
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *World) dispatcher() *eventtools.Dispatcher {
	w.T.Helper()
	names, err := identity.New(identity.Deps{Gen: w.Gen})
	Must(w.T, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: w.Gen, Identity: names})
	Must(w.T, err)
	calculated, err := compute.New(compute.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Market: w.Market, Truth: w.Truth,
		Folders: w.Sessions, Projection: contract,
	})
	Must(w.T, err)
	planned, err := plan.New(plan.Deps{Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, TokenSheets: w.Sheets})
	Must(w.T, err)
	decided, err := decide.New(decide.Deps{
		Store: w.Store, Clock: w.Clock, IDs: w.IDs, Outbox: w.Outbox, Sessions: w.Sessions, OpsCards: w.Ops,
		Notices: w.Notices, AlertChat: AlertChat, Build: "build",
	})
	Must(w.T, err)
	tools, err := eventtools.New(eventtools.Deps{
		Store: w.Store, Contract: contract, Sets: []contracts.ToolSet{calculated, planned, decided}, Secrets: &redact.Set{},
		Log: slog.New(slog.DiscardHandler),
	})
	Must(w.T, err)
	return tools
}

func (w *World) InTx(work func(ctx context.Context, tx store.Tx) error) {
	w.T.Helper()
	Must(w.T, w.Store.InTx(testkit.Context(w.T), work))
}

func (w *World) SQL(sql string, args ...any) {
	w.T.Helper()
	_, err := w.Admin.Exec(testkit.Context(w.T), sql, args...)
	Must(w.T, err)
}

func (w *World) AddArticle(id string) {
	w.T.Helper()
	w.SQL(`INSERT INTO tank.items (item_id, source_id, external_id, url, title, observed_at, status, event_id, session_id)
VALUES ($1::text, 'S01', $1::text, 'https://example.org/' || $1::text, 'Launch', $2, 'WITH_AGENT', $3, $4)`,
		id, w.Clock.Now(), Event, Session)
}

func (w *World) Call(tool string, args any) contracts.ToolCall {
	w.T.Helper()
	raw, err := record.Canonical(args)
	Must(w.T, err)
	w.calls++
	return contracts.ToolCall{
		Tool: tool, SessionID: Session, CallID: fmt.Sprintf("call-%d", w.calls), CalledAt: w.Clock.Now(),
		Raw: json.RawMessage(raw),
	}
}

func OnArticle(call contracts.ToolCall, itemID string) contracts.ToolCall {
	call.Trigger, call.ItemID, call.NewsKey = contracts.NewItem, itemID, contracts.KeyItem(itemID, 0)
	return call
}

func OnQuestion(call contracts.ToolCall, id int64) contracts.ToolCall {
	call.Trigger, call.NewsKey = contracts.UserQuestion, contracts.KeyQuestion(id)
	return call
}

func OnMilestone(call contracts.ToolCall, id string) contracts.ToolCall {
	call.Trigger, call.MilestoneID, call.NewsKey = contracts.Milestone, id, contracts.KeyMilestone(id)
	return call
}

func Write(call contracts.ToolCall) contracts.ResultWriter {
	return func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{
			Text: r.Text, Reason: r.Reason, Images: r.Images, EndsTurn: r.EndsTurn,
		})
		if err != nil {
			return err
		}
		_, err = agentdb.Append(ctx, tx, rows.Message{
			SessionID: call.SessionID, Kind: rows.MessageToolResult, CallID: &call.CallID, Tool: &call.Tool,
			ToolStatus: &r.Status, Content: content, CreatedAt: testkit.Now(),
		})
		return err
	}
}

func (w *World) Run(call contracts.ToolCall) contracts.ToolResult {
	w.T.Helper()
	result, err := w.Tools.Dispatch(testkit.Context(w.T), call, Write(call))
	Must(w.T, err)
	return result
}

func (w *World) Dispatch(tool string, args any) contracts.ToolResult {
	w.T.Helper()
	return w.Run(w.Call(tool, args))
}

func (w *World) Accepted(tool string, args any) record.Record {
	w.T.Helper()
	return w.Shown(w.Dispatch(tool, args))
}

func (w *World) Shown(result contracts.ToolResult) record.Record {
	w.T.Helper()
	if result.Status != rows.ToolOK {
		w.T.Fatalf("%s %s", result.Status, result.Text)
	}
	shown, err := record.DecodeRecord([]byte(result.Text))
	Must(w.T, err)
	return shown
}

func (w *World) Refused(want, tool string, args any) {
	w.T.Helper()
	w.RefusedCall(want, w.Call(tool, args))
}

func (w *World) RefusedCall(want string, call contracts.ToolCall) {
	w.T.Helper()
	if result := w.Run(call); result.Status != rows.ToolRefused || result.Reason != want || result.EndsTurn {
		w.T.Fatalf("%s %q %s, want %q", result.Status, result.Reason, result.Text, want)
	}
}

func (w *World) Event(id string) rows.Event {
	w.T.Helper()
	event, err := eventsdb.Get(testkit.Context(w.T), w.Store, id)
	Must(w.T, err)
	return *event
}

func (w *World) Decisions(eventID string) []eventsdb.StoryDecision {
	w.T.Helper()
	found, err := eventsdb.Decisions(testkit.Context(w.T), w.Store, eventID)
	Must(w.T, err)
	return found
}

func (w *World) Milestones(eventID string) []rows.Milestone {
	w.T.Helper()
	found, err := eventsdb.Load(testkit.Context(w.T), w.Store, eventID)
	Must(w.T, err)
	return found.Milestones
}

func (w *World) Count(table string) int64 {
	w.T.Helper()
	var n int64
	Must(w.T, w.Admin.QueryRow(testkit.Context(w.T), "SELECT count(*) FROM tank."+table).Scan(&n))
	return n
}

func (w *World) Waiting() bool {
	var n int64
	err := w.Admin.QueryRow(testkit.Context(w.T), `SELECT count(*) FROM pg_stat_activity
WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
	return err == nil && n > 0
}
