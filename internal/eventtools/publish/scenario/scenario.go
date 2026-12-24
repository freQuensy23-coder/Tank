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

	"github.com/freQuensy23-coder/Tank/internal/card"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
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
	Session    = "SES-1"
	Event      = "EVT-00000000000000000000000001"
	Survivor   = "EVT-00000000000000000000000009"
	Token      = "world:WLD"
	AlertsChat = int64(-100)
)

type World struct {
	T      *testing.T
	Store  *store.Store
	Admin  *pgx.Conn
	Clock  *clock.Fake
	IDs    *clock.SeqIDs
	Gen    *config.Generation
	Market *Market
	Truth  *Truth
	Outbox *Outbox
	Ops    *OpsCards
	Folder string
	Logs   *Logs
	Tools  *eventtools.Dispatcher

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
		"telegram_messages", "calls", "cards", "watches", "token_analyses", "event_items", "agent_messages", "items",
		"agent_sessions", "events",
	} {
		_, err := w.Admin.Exec(testkit.Context(w.T), "DELETE FROM tank."+table)
		Must(w.T, err)
	}
	w.Clock, w.Logs, w.truths = testkit.Clock(), &Logs{}, 0
	w.Market, w.Truth = &Market{}, &Truth{world: w}
	w.Outbox, w.Ops = &Outbox{clock: w.Clock}, &OpsCards{}
	w.Tools = w.dispatcher(compute.Deps{
		Store: w.Store, Gen: w.Gen, Clock: w.Clock, IDs: w.IDs, Market: w.Market, Truth: w.Truth, OpsCards: w.Ops,
		Folders: folder(w.Folder),
	}, publish.Deps{
		Gen: w.Gen, Clock: w.Clock, Cards: card.New(), Outbox: w.Outbox, OpsCards: w.Ops, AlertsChat: AlertsChat,
		Log: slog.New(w.Logs),
	})
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{Event, Survivor} {
			if err := eventsdb.Insert(ctx, tx, rows.Event{
				EventID: id, Statement: "x", Lifecycle: rows.LifecycleOpen, Stage: "RUMOR", Certainty: "LOW",
				KnownAt: w.Clock.Now(), LastNewsAt: w.Clock.Now(),
			}); err != nil {
				return err
			}
		}
		bound := Event
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: Session, EventID: &bound, Status: rows.SessionOpen, OpenedAt: w.Clock.Now(),
			LastInputAt: w.Clock.Now(), Model: "model", PromptVersion: "prompt",
		})
	})
}

func (w *World) dispatcher(calculation compute.Deps, publication publish.Deps) *eventtools.Dispatcher {
	w.T.Helper()
	names, err := identity.New(identity.Deps{Gen: w.Gen})
	Must(w.T, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: w.Gen, Identity: names})
	Must(w.T, err)
	engine, err := decision.New(decision.Deps{Generation: w.Gen, IDs: w.IDs})
	Must(w.T, err)
	calculation.Engine, calculation.Projection = engine, contract
	calculated, err := compute.New(calculation)
	Must(w.T, err)
	published, err := publish.New(publication)
	Must(w.T, err)
	tools, err := eventtools.New(eventtools.Deps{
		Store: w.Store, Contract: contract, Sets: []contracts.ToolSet{calculated, published}, Secrets: &redact.Set{},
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

func (w *World) Call(tool string, args any, trigger ...string) contracts.ToolCall {
	w.T.Helper()
	raw, err := record.Canonical(args)
	Must(w.T, err)
	w.calls++
	call := contracts.ToolCall{
		Tool: tool, SessionID: Session, CallID: fmt.Sprintf("call-%d", w.calls), CalledAt: w.Clock.Now(),
		Raw: json.RawMessage(raw),
	}
	if len(trigger) > 0 {
		call.Trigger = contracts.InputKind(trigger[0])
	}
	if len(trigger) > 1 {
		call.ItemID = trigger[1]
	}
	return call
}

func Write(call contracts.ToolCall) contracts.ResultWriter {
	return func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
		content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason, Images: r.Images})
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

func (w *World) Dispatch(tool string, args any, trigger ...string) contracts.ToolResult {
	w.T.Helper()
	call := w.Call(tool, args, trigger...)
	result, err := w.Tools.Dispatch(testkit.Context(w.T), call, Write(call))
	Must(w.T, err)
	return result
}

func (w *World) Accepted(tool string, args any, trigger ...string) record.Record {
	w.T.Helper()
	result := w.Dispatch(tool, args, trigger...)
	if result.Status != rows.ToolOK {
		w.T.Fatalf("%s %s", result.Status, result.Text)
	}
	shown, err := record.DecodeRecord([]byte(result.Text))
	Must(w.T, err)
	return shown
}

func (w *World) Refused(want, tool string, args any) {
	w.T.Helper()
	if result := w.Dispatch(tool, args); result.Status != rows.ToolRefused || result.Reason != want {
		w.T.Fatalf("%s %q %s, want %q", result.Status, result.Reason, result.Text, want)
	}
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
