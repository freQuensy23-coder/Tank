package replay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const noCalls = "insufficient_fixture: missing captured analyst tool calls"

func (r *run) capturedTools(ctx context.Context) (err error) {
	if err := r.loader.load(ctx); err != nil {
		return err
	}
	session, err := r.openSession(ctx)
	if err != nil {
		return err
	}
	remove, err := r.workspace(session)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, remove()) }()
	known := newIdentities(r.c.seeds())
	for i := range r.c.calls {
		if err := r.repeat(ctx, session, known, &r.c.calls[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) start() (time.Time, error) {
	if r.world.Mode == CapturedTools {
		if len(r.c.calls) == 0 {
			return time.Time{}, refuse(noCalls)
		}
		return slices.MinFunc(r.c.calls, func(a, b call) int { return a.at.Compare(b.at) }).at, nil
	}
	switch {
	case len(r.c.messages) == 0:
		return time.Time{}, refuse("insufficient_fixture: missing original replay_messages")
	case r.c.messages[0].item == "":
		return time.Time{}, refuse("fresh replay requires an initial item message without an original session id")
	}
	return r.c.messages[0].at, nil
}

func (r *run) openSession(ctx context.Context) (string, error) {
	agent, err := r.world.Gen.Agent()
	if err != nil {
		return "", err
	}
	now := r.world.Clock.Now()
	session := rows.Session{
		SessionID: r.world.IDs.NewID(rows.PrefixSession), Status: rows.SessionOpen, OpenedAt: now, LastInputAt: now,
		SheetRevisions: map[string]int32{}, Model: agent.ModelID, PromptVersion: agent.PromptVersion,
	}
	return session.SessionID, r.world.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return agentdb.AddSession(ctx, tx, session)
	})
}

func (r *run) workspace(session string) (remove func() error, err error) {
	folder := r.services.Sessions.Folder(session)
	remove = func() error { return os.RemoveAll(folder) }
	if err := remove(); err != nil {
		return nil, err
	}
	return remove, os.MkdirAll(filepath.Join(folder, "workspace"), 0o700)
}

func (r *run) repeat(ctx context.Context, session string, known identities, c *call) error {
	if err := r.loader.advance(ctx, c.at); err != nil {
		return err
	}
	arguments, _ := known.apply(c.arguments).(record.Record)
	raw, err := record.Canonical(arguments)
	if err != nil {
		return err
	}
	asked := contracts.ToolCall{
		Tool: c.tool, SessionID: session, CallID: fmt.Sprintf("call-%d", c.n), CalledAt: r.world.Clock.Now(),
		Raw: json.RawMessage(raw),
	}
	asked.ItemID, asked.Trigger = r.incoming(c, arguments)
	r.tools.running(c)
	answer, err := r.services.Dispatcher.Dispatch(ctx, asked, func(
		ctx context.Context, tx store.Tx, answer contracts.ToolResult,
	) error {
		return appendResult(ctx, tx, asked, answer, r.world.Clock.Now())
	})
	whole := r.tools.answer()
	r.tools.running(nil)
	if cause := r.abort.cause(); cause != nil {
		return cause
	}
	if err != nil {
		return err
	}
	if err := known.learn(c.result, whole); err != nil {
		return err
	}
	return known.learn(c.result, result.Shown(answer.Text))
}

func (r *run) incoming(c *call, arguments record.Record) (itemID string, kind contracts.InputKind) {
	for _, m := range r.c.messages {
		if m.at.After(c.at) {
			break
		}
		kind, itemID = m.kind, r.c.itemID(m.item)
	}
	if len(r.c.messages) == 0 && len(r.c.items) > 0 {
		kind, itemID = contracts.NewItem, r.c.items[0].Row.ItemID
	}
	if given := record.Str(arguments, "item_id"); given != "" {
		itemID = given
	}
	return itemID, kind
}

func appendResult(
	ctx context.Context, tx store.Tx, asked contracts.ToolCall, answer contracts.ToolResult, now time.Time,
) error {
	content, err := json.Marshal(rows.ToolResultContent{Text: answer.Text, Reason: answer.Reason, Images: answer.Images})
	if err != nil {
		return err
	}
	_, err = agentdb.Append(ctx, tx, rows.Message{
		SessionID: asked.SessionID, Kind: rows.MessageToolResult, CallID: &asked.CallID, Tool: &asked.Tool,
		ToolStatus: &answer.Status, Content: content, CreatedAt: now,
	})
	return err
}

func panicked(err *error) {
	if recover() != nil {
		*err = fault.Wrap(fault.Panic, nil, "panic during a replay")
	}
}

func (r *run) importSheets(ctx context.Context) error {
	for _, token := range slices.Sorted(maps.Keys(r.c.sheets)) {
		if _, err := r.services.TokenSheets.Import(ctx, token, r.c.sheets[token], r.world.Clock.Now()); err != nil {
			return err
		}
	}
	return nil
}
