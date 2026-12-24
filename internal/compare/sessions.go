package compare

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const (
	firstSession = "1"
	folderRights = 0o700
)

func (p *player) addressed(
	call contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolCall, contracts.ResultWriter) {
	if p.sessions[firstSession] == "" {
		p.sessions[firstSession], p.session = call.SessionID, call.SessionID
	}
	call = p.owned(call)
	if p.session == call.SessionID {
		return call, write
	}
	call.SessionID = p.session
	return call, func(ctx context.Context, tx store.Tx, answer contracts.ToolResult) error {
		return replay.AppendResult(ctx, tx, call, answer, p.engines.world.Clock.Now())
	}
}

func (p *player) owned(call contracts.ToolCall) contracts.ToolCall {
	if owner := p.owners[call.ItemID]; owner == "" || owner == p.session || p.latest[p.session] == "" {
		return call
	}
	call.ItemID, call.Trigger = p.latest[p.session], contracts.NewItem
	return call
}

func (p *player) change(ctx context.Context, call contracts.ToolCall) error {
	var given struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(call.Raw, &given); err != nil {
		return err
	}
	if known := p.sessions[given.Name]; known != "" {
		p.session = known
		return nil
	}
	w := p.engines.world
	agent, err := w.Gen.Agent()
	if err != nil {
		return err
	}
	now := w.Clock.Now()
	session := rows.Session{
		SessionID: w.IDs.NewID(rows.PrefixSession), Status: rows.SessionOpen, OpenedAt: now, LastInputAt: now,
		SheetRevisions: map[string]int32{}, Model: agent.ModelID, PromptVersion: agent.PromptVersion,
	}
	p.sessions[given.Name], p.session = session.SessionID, session.SessionID
	if err := os.MkdirAll(filepath.Join(p.engines.sessions.Folder(session.SessionID), "workspace"), folderRights); err != nil {
		return err
	}
	return w.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return agentdb.AddSession(ctx, tx, session) })
}

func (p *player) received(ctx context.Context, tx store.Tx, sessionID, itemID string) error {
	locked, err := agentdb.LockSessions(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	now, session := p.engines.world.Clock.Now(), locked[sessionID]
	session.LastInputAt = now
	if err := agentdb.SaveSession(ctx, tx, session); err != nil {
		return err
	}
	number, err := agentdb.AnalysisNumber(ctx, tx, sessionID, itemID)
	if err != nil {
		return err
	}
	key := contracts.KeyItem(itemID, number)
	_, err = agentdb.Append(ctx, tx, rows.Message{
		SessionID: sessionID, Kind: rows.MessageInput, DedupKey: &key, Content: json.RawMessage(`{"payload":{}}`), CreatedAt: now,
	})
	return err
}
