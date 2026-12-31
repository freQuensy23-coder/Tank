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
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	marketTruthTool = "get_market_truth"

	noCalls  = "insufficient_fixture: missing captured analyst tool calls"
	noAnchor = "insufficient_fixture: the case does not hold the anchor of its market truth"
)

type received struct {
	taken             int
	kind              contracts.InputKind
	item, date, about string
}

func (r *run) capturedTools(ctx context.Context) (err error) {
	if err := r.runnable(); err != nil {
		return err
	}
	if err := r.loader.load(ctx); err != nil {
		return err
	}
	session, err := r.openSession(ctx)
	if err != nil {
		return err
	}
	remove, err := r.workspace(session.SessionID)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, remove()) }()
	known := newIdentities(r.c.seeds())
	if r.c.story.eventID != "" {
		known.named[r.c.story.eventID] = session.EventID
	}
	for i := range r.c.calls {
		if err := r.repeat(ctx, session, known, &r.c.calls[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) runnable() error {
	for i := range r.c.calls {
		c := &r.c.calls[i]
		if !r.services.Dispatcher.Has(c.tool) {
			return refuse("This case uses the tool %s, which does not exist", c.tool)
		}
		if c.tool != marketTruthTool || record.Truthy(c.arguments["public_at"]) || r.c.story.knownAt != nil {
			continue
		}
		public := recordedAnchor(c.result)
		if public == "" {
			return refuse(noAnchor)
		}
		c.arguments = record.CloneRecord(c.arguments)
		c.arguments["public_at"] = public
	}
	return nil
}

func recordedAnchor(result any) string {
	shown, _ := result.(record.Record)
	for _, entry := range record.List(shown, "market_truth") {
		analysis, _ := entry.(record.Record)
		if at := record.Str(analysis, "event_public_at"); at != "" {
			return at
		}
	}
	return ""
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

func (r *run) openSession(ctx context.Context) (rows.Session, error) {
	agent, err := r.world.Gen.Agent()
	if err != nil {
		return rows.Session{}, err
	}
	now := r.world.Clock.Now()
	event := rows.Event{
		EventID: r.world.IDs.NewID(rows.PrefixEvent), Lifecycle: rows.LifecycleOpen, KnownAt: now, LastNewsAt: now,
	}
	if r.c.story.knownAt != nil {
		event.KnownAt = *r.c.story.knownAt
	}
	if len(r.c.items) > 0 && r.c.items[0].Row.Title != nil {
		event.Statement = *r.c.items[0].Row.Title
	}
	session := rows.Session{
		SessionID: r.world.IDs.NewID(rows.PrefixSession), EventID: event.EventID, Status: rows.SessionOpen,
		OpenedAt: now, LastInputAt: now, SheetRevisions: map[string]int32{}, Model: agent.ModelID,
		PromptVersion: agent.PromptVersion,
	}
	return session, r.world.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.Create(ctx, tx, event); err != nil {
			return err
		}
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

func (r *run) repeat(ctx context.Context, session rows.Session, known identities, c *call) error {
	if err := r.loader.advance(ctx, c.at); err != nil {
		return err
	}
	arguments, _ := known.apply(c.arguments).(record.Record)
	raw, err := record.Canonical(arguments)
	if err != nil {
		return err
	}
	if err := r.receiveNews(ctx, session, c.at); err != nil {
		return err
	}
	asked := contracts.ToolCall{
		Tool: c.tool, SessionID: session.SessionID, EventID: session.EventID, ItemID: r.news.item, MilestoneID: r.news.date,
		NewsKey: r.news.about, Trigger: r.news.kind, CallID: fmt.Sprintf("call-%d", c.n), CalledAt: r.world.Clock.Now(),
		Raw: json.RawMessage(raw),
	}
	r.tools.running(c)
	answer, err := r.services.Dispatcher.Dispatch(ctx, asked, func(
		ctx context.Context, tx store.Tx, answer contracts.ToolResult,
	) error {
		return AppendResult(ctx, tx, asked, answer, r.world.Clock.Now())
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

func (r *run) receiveNews(ctx context.Context, session rows.Session, now time.Time) error {
	if len(r.c.messages) == 0 && len(r.c.items) > 0 && r.news.about == "" {
		return r.receiveItem(ctx, session, contracts.NewItem, r.c.items[0].Row.ItemID)
	}
	for ; r.news.taken < len(r.c.messages); r.news.taken++ {
		m := r.c.messages[r.news.taken]
		if m.at.After(now) {
			return nil
		}
		var err error
		if m.item == "" {
			err = r.receiveDate(ctx, m.at, m.date)
		} else {
			err = r.receiveItem(ctx, session, m.kind, r.c.itemID(m.item))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *run) receiveItem(ctx context.Context, session rows.Session, kind contracts.InputKind, itemID string) error {
	r.news.kind, r.news.item, r.news.date, r.news.about = kind, itemID, "", contracts.KeyItem(itemID, 0)
	return r.world.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.GiveToAgent(ctx, tx, itemID, session.EventID, session.SessionID, rows.Route{})
		return err
	})
}

func (r *run) receiveDate(ctx context.Context, at time.Time, name string) error {
	return r.world.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		due, err := eventsdb.DueMilestones(ctx, tx, at)
		if err != nil {
			return err
		}
		if name != "" {
			priced, err := eventsdb.PricedMilestones(ctx, tx, at)
			if err != nil {
				return err
			}
			due = slices.DeleteFunc(append(due, priced...), func(m rows.Milestone) bool { return m.Text != name })
		}
		if len(due) == 0 {
			return diverge(notFired)
		}
		id := due[0].MilestoneID
		r.news.kind, r.news.item, r.news.date, r.news.about = contracts.Milestone, "", id, contracts.KeyMilestone(id)
		_, err = eventsdb.SetMilestone(ctx, tx, id, rows.MilestoneFired, at)
		return err
	})
}

func AppendResult(
	ctx context.Context, tx store.Tx, asked contracts.ToolCall, answer contracts.ToolResult, now time.Time,
) error {
	content, err := json.Marshal(rows.ToolResultContent{
		Text: answer.Text, Reason: answer.Reason, Images: answer.Images, EndsTurn: answer.EndsTurn,
	})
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
